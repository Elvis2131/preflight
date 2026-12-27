"""What preflight.json sends to test a path of the design is accepted by the code behind it, and does what the path is about."""
import base64
import json
import unittest
import uuid

from standin import DynamoDB, Events, HERE, Recorder, fleet, load

from live import Live

SPEC = json.loads((HERE / "preflight.json").read_text())
TESTS = {test["path"]: test["send"] for test in SPEC["tests"]}
NOW = 1_800_000_000_000
STREAM = "arn:aws:kinesis:eu-west-1:000000000000:stream/telemetry"


def messages(path, since=NOW):
    """The messages of a test, a few milliseconds apart, as Preflight fills them in."""
    return [text.replace("{{now_ms}}", str(since + 3 * i)).replace("{{uuid}}", str(uuid.uuid4())) for i, text in enumerate(TESTS[path]["messages"])]


class Journeys(unittest.TestCase):
    def setUp(self):
        self.dynamodb, self.sqs = DynamoDB(), Recorder()

    def test_every_message_can_be_read(self):
        for path, send in TESTS.items():
            for text in messages(path) if "messages" in send else []:
                self.assertEqual(fleet.read_message(text.encode(), NOW, send.get("topic", ""))["kind"], "telemetry", path)

    def test_position_is_stored(self):
        writer = load("position-writer", {"dynamodb": self.dynamodb, "sqs": self.sqs}, POSITIONS_TABLE="positions", UNREAD_QUEUE_URL="unread")
        for path in ("position", "driving_alert", "live_map"):
            before = self.dynamodb.writes
            writer.handler({"Records": [{"eventID": f"shard:{i}", "eventSourceARN": STREAM, "kinesis": {
                "data": base64.b64encode(text.encode()).decode(), "partitionKey": TESTS[path].get("topic", "test"),
                "approximateArrivalTimestamp": NOW / 1000}} for i, text in enumerate(messages(path))]}, None)
            self.assertEqual((self.dynamodb.writes, self.sqs.sent), (before + 1, []), path)
            self.dynamodb.items.clear()

    def test_driving_alert_reaches_the_alert_history(self):
        bus, sns = Events(), Recorder()
        trips = load("trips", {}, TELEMETRY_STREAM="stream", POSITIONS_TABLE="positions", EVENT_BUS="bus")
        found = trips.Trips(self.dynamodb, bus, None)
        for text in messages("position") + messages("driving_alert", NOW + 1000):  # the one before it leaves no trip behind
            found.take({"Data": text.encode(), "PartitionKey": "test", "ApproximateArrivalTimestamp": trips.datetime.fromtimestamp(NOW / 1000, trips.timezone.utc)})
        self.assertEqual([event["DetailType"] for event in bus.taken], ["Trip started", "Harsh braking", "Trip ended"])

        handler = load("alert-handler", {"dynamodb": self.dynamodb, "sns": sns}, ALERTS_TABLE="alerts", ALERTS_TOPIC_ARN="topic")
        handler.handler({"Records": [{"messageId": str(i), "body": json.dumps(
            {"id": str(uuid.uuid4()), "detail-type": event["DetailType"], "detail": json.loads(event["Detail"])})} for i, event in enumerate(bus.taken)]}, None)
        self.assertEqual(([message["Subject"] for message in sns.sent], len([1 for table, _ in self.dynamodb.items if table == "alerts"])), (["Harsh braking"], 1))

    def test_send_command_is_for_the_vehicle_that_position_reports(self):
        live = Live()
        live.take(json.loads(messages("position")[0]))
        send = TESTS["send_command"]
        _, vehicles, vehicle, commands = send["path"].split("/")
        self.assertEqual((send["method"], vehicles, commands), ("POST", "vehicles", "commands"))
        self.assertIsNotNone(live.vehicle(vehicle, NOW))
        self.assertIn(json.loads(send["body"])["action"], fleet.ACTIONS)


if __name__ == "__main__":
    unittest.main()
