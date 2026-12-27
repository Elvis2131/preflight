import http.client
import json
import threading
import time
import unittest

from standin import DynamoDB, Recorder, fleet, load, telemetry

from live import Live
from stream import StreamAway

ENVIRONMENT = {"TELEMETRY_STREAM": "stream", "POSITIONS_TABLE": "positions", "ALERTS_TABLE": "alerts", "COMMANDS_QUEUE_URL": "commands"}
NUMBER = "0a1b2c3d-0000-4000-8000-000000000001"


def command(at=1000, **other):
    return {"kind": "command", "id": NUMBER, "vehicle": "V-001", "action": "flash_lights", "issued_at": at, "expires_at": at + 60_000, **other}


class InMemory(unittest.TestCase):
    def setUp(self):
        self.live = Live()
        self.live.take(telemetry(at=1000))

    def state(self, now=2000):
        return [c["state"] for c in self.live.vehicle("V-001", now)["commands"]]

    def test_a_late_position_goes_into_the_trail_only(self):
        self.live.take(telemetry(at=5000))
        self.live.take(telemetry(at=3000, lat=1))
        self.live.take(telemetry(at=3000, lat=1))
        shown = self.live.vehicle("V-001", 6000)
        self.assertEqual((shown["at"], [at for at, _, _ in shown["trail"]]), (5000, [1000, 3000, 5000]))

    def test_states(self):
        for state, message, now in (("driving", telemetry(at=2000), 3000), ("standing", telemetry(at=4000, speed_kmh=0), 5000),
                                    ("no signal", telemetry(at=6000), 60_000), ("parked", telemetry(at=8000, ignition=False), 10**9)):
            self.live.take(message)
            self.assertEqual(self.live.vehicle("V-001", now)["state"], state)

    def test_a_command_from_the_queue_to_the_answer(self):
        self.live.asked(command())
        self.assertEqual(self.state(), ["waiting"])
        self.live.take(command())
        self.assertEqual(self.state(), ["sent"])
        self.live.take({"kind": "answer", "id": NUMBER, "vehicle": "V-002", "at": 2000, "result": "done"})
        self.assertEqual(self.state(), ["sent"])  # another vehicle cannot answer for it
        self.live.take({"kind": "answer", "id": NUMBER, "vehicle": "V-001", "at": 2000, "result": "done"})
        self.live.take({"kind": "answer", "id": NUMBER, "vehicle": "V-001", "at": 9000, "result": "again"})
        answered, = self.live.vehicle("V-001", 10**9)["commands"]
        self.assertEqual((answered["state"], answered["answered_at"], answered["result"]), ("answered", 2000, "done"))

    def test_a_command_without_an_answer_in_time(self):
        self.live.take(command())
        self.assertEqual((self.state(61_000), self.state(61_001)), (["sent"], ["no answer"]))

    def test_old_commands_are_forgotten(self):
        for n in range(600):
            self.live.asked(command(id=f"{n:08}" + NUMBER[8:]))
        self.assertEqual(len(self.live.commands), 500)


class OverHTTP(unittest.TestCase):
    def setUp(self):
        self.table, self.queue = DynamoDB(), Recorder()
        self.app = load("fleet-services", {}, **ENVIRONMENT)
        self.services = self.app.Handler.services = self.app.Services(self.table, self.queue)
        self.services.reading = threading.current_thread()
        self.now = fleet.now_ms()
        self.services.live.take(telemetry(at=self.now))
        self.server = self.app.Server(("127.0.0.1", 0), self.app.Handler)
        threading.Thread(target=self.server.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True).start()
        self.connection = http.client.HTTPConnection(*self.server.server_address, timeout=5)

    def tearDown(self):
        self.connection.close()
        self.server.shutdown()
        self.server.server_close()

    def ask(self, method, path, body=None, kind="application/json"):
        self.connection.request(method, path, body, {"Content-Type": kind} if body is not None else {})
        answer = self.connection.getresponse()
        self.headers, data = answer.headers, answer.read()
        return answer.status, json.loads(data) if answer.headers.get_content_type() == "application/json" else data

    def test_the_page_and_its_files(self):
        for path, kind in (("/", "text/html"), ("/map.js", "text/javascript"), ("/style.css", "text/css"), ("/icon.svg", "image/svg+xml")):
            status, data = self.ask("GET", path)
            self.assertEqual((status, self.headers.get_content_type(), len(data) > 100), (200, kind, True))
        self.assertIn("default-src 'self'", self.headers["Content-Security-Policy"])

    def test_the_page_asks_no_other_address(self):
        for file, (_, data) in self.app.PAGE.items():
            self.assertNotRegex(data.decode().replace("http://www.w3.org/2000/svg", ""), "https?://|//[a-z]+[.]", file)

    def test_vehicles(self):
        status, answer = self.ask("GET", "/vehicles")
        self.assertEqual((status, [v["vehicle"] for v in answer["vehicles"]]), (200, ["V-001"]))
        self.assertEqual(self.ask("GET", "/vehicles/V-001")[1]["vehicle"]["state"], "driving")
        self.assertEqual(self.ask("GET", "/vehicles/V-009")[0], 404)

    def test_trips_and_alerts_newest_first(self):
        for n in range(60):
            self.table.items["positions", f"trip#V-001#{n}"] = fleet.to_item({"id": f"trip#V-001#{n}", "vehicle": "V-001", "started_at": n})
        self.table.items["positions", "position#V-001"] = fleet.to_item({"id": "position#V-001"})
        self.table.items["alerts", "alert#1"] = fleet.to_item({"id": "alert#1", "vehicle": "V-002", "at": 5})
        trips = self.ask("GET", "/trips")[1]["trips"]
        self.assertEqual([t["started_at"] for t in trips], list(range(59, 9, -1)))
        self.assertEqual(len(self.ask("GET", "/alerts")[1]["alerts"]), 1)
        self.assertEqual(self.ask("GET", "/alerts?vehicle=V-001")[1]["alerts"], [])

    def test_a_command_goes_to_the_queue(self):
        status, answer = self.ask("POST", "/vehicles/V-001/commands", '{"action": "lock_doors"}')
        sent, = self.queue.sent
        message = json.loads(sent["MessageBody"])
        self.assertEqual((status, sent["QueueUrl"], message["id"]), (202, "commands", answer["id"]))
        fleet.check_command(message)
        self.assertEqual(self.ask("GET", "/vehicles/V-001")[1]["vehicle"]["commands"][0]["state"], "waiting")

    def test_what_is_refused(self):
        good = '{"action": "lock_doors"}'
        for status, method, path, body, kind in (
                (400, "POST", "/vehicles/V-001/commands", "nonsense", "application/json"),
                (400, "POST", "/vehicles/V-001/commands", "[]", "application/json"),
                (400, "POST", "/vehicles/V-001/commands", '{"action": "open_the_roof"}', "application/json"),
                (400, "POST", "/vehicles/V-001/commands", '{"action": ["lock_doors"]}', "application/json"),
                (413, "POST", "/vehicles/V-001/commands", "x" * 1001, "application/json"),
                (415, "POST", "/vehicles/V-001/commands", good, "text/plain"),
                (415, "POST", "/vehicles/V-001/commands", good, "application/x-www-form-urlencoded"),
                (404, "POST", "/vehicles/V-009/commands", good, "application/json"),
                (404, "POST", "/vehicles/commands", good, "application/json"),
                (404, "GET", "/../app.py", None, None), (404, "GET", "/app.py", None, None), (404, "GET", "/vehicles/", None, None)):
            with self.subTest(f"{method} {path} {body and body[:30]}"):
                self.assertEqual(self.ask(method, path, body, kind)[0], status)
        self.assertEqual(self.queue.sent, [])

    def test_an_error_of_aws_says_nothing_about_the_inside(self):
        self.table.fails["scan"] = self.queue.fails["send_message"] = 1
        words = {"error": "This does not work right now. Try again in a moment."}
        self.assertEqual(self.ask("GET", "/trips"), (503, words))
        self.assertEqual(self.ask("GET", "/trips"), (503, words))  # the same answer again, without asking AWS once more
        self.assertEqual(self.ask("POST", "/vehicles/V-001/commands", '{"action": "lock_doors"}'), (503, words))
        self.assertEqual(self.headers["Server"], "fleet")

    def test_health(self):
        self.assertEqual(self.ask("GET", "/health"), (200, {"ok": True, "stream_answered_seconds_ago": None}))
        self.services.reading = threading.Thread()  # one that does not run
        self.assertEqual(self.ask("GET", "/health")[0], 503)


class Following(unittest.TestCase):
    def test_positions_come_from_the_table_after_a_restart_and_then_from_the_stream(self):
        table, stop = DynamoDB(), threading.Event()
        services = load("fleet-services", {}, **ENVIRONMENT).Services(table, Recorder())
        for vehicle, at in (("V-001", 5000), ("V-002", 5000)):
            table.items["positions", "position#" + vehicle] = fleet.to_item({"id": "position#" + vehicle, **telemetry(vehicle, at=at)})
        table.fails["scan"] = 1  # the table is away at first
        rounds = []

        class Reader:
            def read(self):
                rounds.append(None)
                if len(rounds) == 2:
                    raise StreamAway("away")
                yield {"Data": json.dumps(telemetry(at=9000)).encode(), "PartitionKey": "", "ApproximateArrivalTimestamp": Now}
                yield {"Data": b"nonsense", "PartitionKey": "", "ApproximateArrivalTimestamp": Now}

            def pause(self):
                return 0

        class Now:
            timestamp = staticmethod(time.time)

        services.positions.read_at = None
        stop.wait = lambda _: (setattr(services.positions, "read_at", None), len(rounds) > 3 and stop.set())
        services.follow(Reader(), stop)
        self.assertEqual({v["vehicle"]: v["at"] for v in services.live.vehicles(10_000)}, {"V-001": 9000, "V-002": 5000})


if __name__ == "__main__":
    unittest.main()
