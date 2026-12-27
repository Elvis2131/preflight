"""The vehicles' side: the unit that does commands, the relay that brings them where Floci does not, and the check."""
import contextlib
import io
import json
import os
import sys
import types
import unittest
import urllib.error
from unittest import mock

from standin import Client, Failing, fleet, telemetry

# The tests need no paho. Each unit gets a client of its own that notes what it was asked.
paho = mock.MagicMock()
paho.mqtt.client.Client = lambda *_, **__: mock.MagicMock()
sys.modules.update({"paho": paho, "paho.mqtt": paho.mqtt, "paho.mqtt.client": paho.mqtt.client})

import check  # noqa: E402  (they import paho, so the stand-in comes first)
import floci  # noqa: E402
import unit  # noqa: E402

NUMBER = "0a1b2c3d-0000-4000-8000-00000000000"


def command(n=1, **other):
    now = fleet.now_ms()
    return {"kind": "command", "id": f"{NUMBER}{n}", "vehicle": "V-001", "action": "flash_lights", "issued_at": now, "expires_at": now + 60_000, **other}


class ResourceNotFoundException(Exception):
    """No vehicle with this name is connected."""


class IotData(Client):
    def __init__(self, *connected):
        super().__init__()
        self.connected, self.sent = set(connected), []
        self.exceptions.ResourceNotFoundException = ResourceNotFoundException

    def send_direct_message(self, clientId, topic, payload):
        self.may_fail("send_direct_message")
        if clientId not in self.connected:
            raise ResourceNotFoundException
        self.sent.append((clientId, topic, json.loads(payload)))


class Relay(unittest.TestCase):
    def relay(self, iot, *messages):
        """A relay for V-001 whose stream has these messages."""
        with mock.patch.object(fleet, "client", {"iot-data": iot, "kinesis": Client()}.__getitem__):
            relay = floci.CommandRelay({"V-001"}, ["stream"], stop=mock.Mock())
        records = [{"Data": json.dumps(message).encode(), "ApproximateArrivalTimestamp": mock.Mock(timestamp=lambda: fleet.now_ms() / 1000)}
                   for message in messages]
        relay.readers = [types.SimpleNamespace(read=lambda: [records.pop(0) for _ in list(records)])]
        return relay

    @staticmethod
    def rounds(relay, many=1):
        relay.stop.is_set.side_effect = [False] * many + [True]
        relay.run()

    def test_hands_a_command_to_its_vehicle_once(self):
        iot, wanted = IotData("V-001", "V-002"), command()
        relay = self.relay(iot, telemetry(), {"kind": "command"}, command(2, vehicle="V-002"), wanted)
        self.rounds(relay, 2)
        self.assertEqual(iot.sent, [("V-001", "fleet/V-001/commands", wanted)])
        self.assertTrue(relay.ready.is_set())

    def test_a_command_waits_while_its_vehicle_has_no_signal(self):
        iot = IotData()
        relay = self.relay(iot, command())
        self.rounds(relay, 2)
        self.assertEqual((iot.sent, len(relay.waiting)), ([], 1))
        iot.connected.add("V-001")
        self.rounds(relay, 2)
        self.assertEqual((len(iot.sent), relay.waiting), (1, {}))

    def test_a_command_waits_while_floci_does_not_answer(self):
        iot = IotData("V-001")
        iot.fails["send_direct_message"] = 1
        relay = self.relay(iot, command())
        self.rounds(relay)
        self.assertEqual(iot.sent, [])
        self.rounds(relay)
        self.assertEqual(len(iot.sent), 1)

    def test_a_command_that_expired_is_dropped(self):
        iot = IotData("V-001")
        relay = self.relay(iot, command(expires_at=fleet.now_ms() - 1))
        self.rounds(relay)
        self.assertEqual((iot.sent, relay.waiting), ([], {}))


class Unit(unittest.TestCase):
    def setUp(self):
        self.told = []
        with mock.patch.dict(os.environ, AWS_ENDPOINT_URL="http://localhost:4566"):
            self.unit = unit.Unit("V-001", on_command=self.told.append)

    def arrives(self, message):
        self.unit.client.on_message(None, None, mock.Mock(payload=message if isinstance(message, bytes) else json.dumps(message).encode()))

    def answers(self):
        sent = [call.args for call in self.unit.client.publish.call_args_list]
        return [json.loads(data)["id"] for topic, data in sent if topic == "fleet/V-001/answers"]

    def test_asks_for_its_commands_when_it_is_connected(self):
        self.unit.client.on_connect(self.unit.client, None, None, mock.Mock(is_failure=False), None)
        self.unit.client.subscribe.assert_called_once_with("fleet/V-001/commands", qos=1)

    def test_a_command_that_comes_twice_is_done_once_and_answered_twice(self):
        asked = command()
        self.arrives(asked)
        self.arrives(asked)  # again before it is done: there is nothing to answer yet
        self.assertEqual((self.told, self.answers()), ([asked], []))
        self.unit.answer(asked["id"])
        self.arrives(asked)
        self.assertEqual((self.told, self.answers()), ([asked], [asked["id"]] * 2))

    def test_leaves_alone_what_is_not_for_it(self):
        for other in (b"\xff", b"[]", command(vehicle="V-002"), command(expires_at=fleet.now_ms() - 1), command(action="open_the_roof")):
            self.arrives(other)
        self.assertEqual((self.told, self.answers()), ([], []))


UNAVAILABLE = 503, {"error": "This does not work right now. Try again in a moment."}


class Answer(io.BytesIO):
    status = 200


class Checking(unittest.TestCase):
    def setUp(self):
        self.said = io.StringIO()
        self.enterContext(contextlib.redirect_stdout(self.said))
        self.enterContext(mock.patch.object(check.time, "sleep"))
        self.check = check.Check("http://floci", "http://api", patience=0)
        self.check.queues = ["http://floci/000000000000/failed"]
        self.check.unit = mock.Mock()

    def test_a_step_that_failed_counts_and_says_so(self):
        for error, wanted in ((check.Missing("not there"), "MISSING  a step\n         not there\n"),
                              (check.Wrong("not right"), "WRONG    a step\n         not right\n"),
                              (Failing(), "MISSING  a step\n         The check could not go on here (Failing). Is Floci still running?\n")):
            with self.subTest(type(error).__name__):
                self.said.truncate(self.said.seek(0))
                failed = self.check.failed
                self.assertIsNone(self.check.step("a step", mock.Mock(side_effect=error)))
                self.assertEqual((self.check.failed, self.said.getvalue()), (failed + 1, wanted))
        self.assertTrue(self.check.step("a step", lambda: None))
        self.assertEqual(self.check.failed, 3)

    def test_tells_what_is_gone_from_what_is_wrong(self):
        sent = telemetry()
        self.check.same(sent, sent)
        with self.assertRaises(check.Missing):
            self.check.same(None, sent)
        with self.assertRaisesRegex(check.Wrong, "^speed_kmh is 90 and was sent as 40$"):
            self.check.same(telemetry(speed_kmh=90), sent)

    def test_goes_on_to_the_end_when_floci_and_the_api_go_away(self):
        def healthy_and_then_gone(request, timeout):
            if str(request).endswith("/_floci/health"):
                return contextlib.nullcontext()
            if getattr(request, "full_url", "").endswith("/health"):
                return contextlib.closing(Answer(b'{"stream_answered_seconds_ago": 1}'))
            raise urllib.error.URLError(ConnectionRefusedError())
        gone = mock.Mock(**{"get_paginator.side_effect": Failing})
        with mock.patch.object(sys, "argv", ["check.py", "--wait", "0"]), \
                mock.patch.dict(os.environ, AWS_ENDPOINT_URL="http://floci", FLEET_API="http://api", AWS_REGION="us-east-1"), \
                mock.patch.object(fleet, "client", lambda _: gone), mock.patch.object(floci, "wired", lambda *_: ["http://floci/000000000000/q"]), \
                mock.patch.object(floci, "CommandRelay"), mock.patch.object(check, "Unit"), \
                mock.patch("urllib.request.urlopen", healthy_and_then_gone), self.assertRaises(SystemExit) as end:
            check.main()
        said = self.said.getvalue()
        self.assertEqual((end.exception.code, said.count("\nok  "), said.count("\nMISSING  ")), (1, 3, 8), said)
        self.assertTrue(said.endswith("\n8 of the steps did not work.\n"), said)

    def test_tells_a_wrong_answer_of_the_api_from_none(self):
        self.check.ask_api = mock.Mock(side_effect=[(202, {}), UNAVAILABLE])
        self.check.check_command()
        self.assertEqual([line[:8].strip() for line in self.said.getvalue().splitlines() if line[0] != " "], ["WRONG", "MISSING"])
        self.assertEqual(self.check.failed, 2)

    def test_the_answer_of_the_vehicle_may_take_a_while(self):
        self.check.patience, self.check.received = 60, {"c-1": command()}
        looks = [UNAVAILABLE] + [(200, {"vehicle": {"commands": [{"id": "c-1", "state": state}]}}) for state in ("sent", "answered")]
        self.check.ask_api = mock.Mock(side_effect=[(400, {}), (202, {"id": "c-1"}), *looks])
        self.check.check_command()
        self.assertEqual((self.check.failed, self.said.getvalue().count("ok  ")), (0, 4), self.said.getvalue())

    def test_a_trip_and_its_alert(self):
        """The API answers with what the vehicle has sent. Twice it is not there for a moment."""
        sent, looks = [], []

        def alerts():
            looks.append(1)
            braked = next(message["at"] for message in sent if message["speed_kmh"] == 12)
            alert = {"type": "Harsh braking", "at": braked, "from_kmh": 50, "to_kmh": 12, "state": "sent" if len(looks) > 4 else "new"}
            return UNAVAILABLE if len(looks) in (1, 3) else (200, {"alerts": [alert]})

        def trips():
            return 200, {"trips": [{"started_at": sent[0]["at"], "ended_at": sent[-1]["at"], "state": "ended", "max_speed_kmh": 50,
                                    "harsh_brakings": 1, "speedings": 0}]}
        self.check.patience = 60
        self.check.unit.send = lambda _, message: sent.append(message)
        self.check.ask_api = lambda path: trips() if path.startswith("/trips?") else alerts()
        self.check.check_trip()
        self.assertEqual((self.check.failed, self.said.getvalue().count("ok  "), len(looks)), (0, 2, 5), self.said.getvalue())

    def test_says_where_the_log_of_a_function_is(self):
        self.check.functions = mock.Mock()
        pages = self.check.functions.get_paginator.return_value.paginate
        arn = "arn:aws:lambda:us-east-1:000000000000:function:preflight-alert-handler"
        for state, wanted in (("Enabled", "CloudWatch Logs of Floci, in the group /aws/lambda/preflight-alert-handler."), ("Disabled", "is switched off")):
            pages.return_value = [{"EventSourceMappings": [{"FunctionArn": arn, "State": state}]}]
            self.assertIn(wanted, self.check.trigger("alert-handler"))


if __name__ == "__main__":
    unittest.main()
