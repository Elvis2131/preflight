import json
import unittest

from standin import Failing, Recorder, fleet, load

NUMBER = "0a1b2c3d-0000-4000-8000-000000000001"


def command(**other):
    now = fleet.now_ms()
    return {"kind": "command", "id": NUMBER, "vehicle": "V-001", "action": "flash_lights", "issued_at": now, "expires_at": now + 60_000, **other}


class CommandSender(unittest.TestCase):
    def setUp(self):
        self.iot = Recorder()
        self.app = load("command-sender", {"iot-data": self.iot})

    def handle(self, *bodies):
        return self.app.handler({"Records": [{"messageId": f"m-{n}", "body": body if isinstance(body, str) else json.dumps(body)}
                                             for n, body in enumerate(bodies)]}, None)

    def test_sends_with_qos_1_and_an_expiry(self):
        wanted = command()
        self.handle({**wanted, "secret": "stays here"})
        sent, = self.iot.sent
        self.assertEqual((sent["topic"], sent["qos"], json.loads(sent["payload"])), ("fleet/V-001/commands", 1, wanted))
        self.assertTrue(55 <= sent["messageExpiry"] <= 60)

    def test_the_expiry_stays_within_what_iot_core_takes(self):
        self.handle(command(expires_at=fleet.now_ms() + 300), command(expires_at=fleet.now_ms() + 10**12))
        self.assertEqual([sent["messageExpiry"] for sent in self.iot.sent], [1, 604_800])

    def test_drops_what_has_expired(self):
        self.handle(command(expires_at=fleet.now_ms() - 1))
        self.assertEqual(self.iot.sent, [])

    def test_never_sends_what_is_no_known_command(self):
        for bad in ("nonsense", "[]", "{}", command(action="open_the_roof"), command(action=None), command(action=["flash_lights"]),
                    command(vehicle="V-001/telemetry"), command(vehicle="+"), command(id="1"), command(expires_at=None), command(kind="answer")):
            with self.subTest(str(bad)[:80]):
                self.setUp()
                with self.assertRaisesRegex(RuntimeError, "1 of 2 .* m-0$"):
                    self.handle(bad, command())
                self.assertEqual(len(self.iot.sent), 1)  # the good one

    def test_an_error_of_iot_core_leaves_the_command_in_the_queue(self):
        self.iot.fails["publish"] = 1
        with self.assertRaises(Failing):
            self.handle(command())


if __name__ == "__main__":
    unittest.main()
