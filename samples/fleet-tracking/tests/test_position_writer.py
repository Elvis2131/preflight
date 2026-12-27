import base64
import json
import unittest

from standin import DynamoDB, Failing, Recorder, load, telemetry

NOW = 1_800_000_000_000


def batch(*messages):
    """An event as Lambda and Floci send it. A message is a dict, or bytes as they are."""
    return {"Records": [{
        "eventID": f"shardId-000000000001:{n}", "eventSourceARN": "arn:aws:kinesis:eu-west-1:000000000000:stream/telemetry",
        "kinesis": {"partitionKey": "${topic()}", "sequenceNumber": str(n), "approximateArrivalTimestamp": NOW / 1000,
                    "data": base64.b64encode(m if isinstance(m, bytes) else json.dumps(m).encode()).decode()}} for n, m in enumerate(messages)]}


class PositionWriter(unittest.TestCase):
    def setUp(self):
        self.table, self.queue = DynamoDB(), Recorder()
        self.app = load("position-writer", {"dynamodb": self.table, "sqs": self.queue}, POSITIONS_TABLE="positions", UNREAD_QUEUE_URL="unread")

    def handle(self, *messages):
        return self.app.handler(batch(*messages), None)

    def stored(self, vehicle="V-001"):
        return self.table.stored("positions", "position#" + vehicle)

    def notes(self):
        return [json.loads(entry["MessageBody"]) for sent in self.queue.sent for entry in sent["Entries"]]

    def test_stores_the_position(self):
        self.handle(telemetry(at=5))
        self.assertEqual(self.stored(), {"id": "position#V-001", **{k: v for k, v in telemetry(at=5).items() if k != "kind"}})

    def test_an_older_or_repeated_one_changes_nothing(self):
        self.handle(telemetry(at=5, lat=1))
        self.handle(telemetry(at=4, lat=2), telemetry(at=5, lat=3))
        self.assertEqual((self.stored()["at"], self.stored()["lat"]), (5, 1))

    def test_the_newest_of_a_batch_counts_whatever_the_order(self):
        self.handle(telemetry(at=7), telemetry(at=9), telemetry(at=8), telemetry("V-002", at=3))
        self.assertEqual((self.stored()["at"], self.stored("V-002")["at"], self.table.writes), (9, 3, 2))

    def test_other_kinds_are_skipped_quietly(self):
        self.handle({"kind": "command", "id": "x"}, {"kind": "answer"})
        self.assertEqual((self.table.items, self.queue.sent), ({}, []))

    def test_an_unreadable_message_is_noted_and_holds_up_nothing(self):
        self.handle(b"nonsense", telemetry(at=5))
        self.assertEqual(self.stored()["at"], 5)
        self.assertEqual(self.notes(), [{
            "from": "position-writer", "reason": "it is not JSON", "stream": "arn:aws:kinesis:eu-west-1:000000000000:stream/telemetry",
            "shard": "shardId-000000000001", "sequence_number": "0", "arrived_at": NOW}])

    def test_notes_go_out_ten_at_a_time(self):
        self.handle(*[b"nonsense"] * 23)
        self.assertEqual([len(sent["Entries"]) for sent in self.queue.sent], [10, 10, 3])

    def test_an_error_of_aws_fails_the_batch_and_the_next_try_works(self):
        messages = b"nonsense", telemetry(at=5), telemetry("V-002", at=6)
        for client, call in ((self.table, "put_item"), (self.queue, "send_message_batch")):
            client.fails[call] = 1
            with self.assertRaises(Failing):
                self.handle(*messages)
            self.assertEqual(self.notes(), [])
        self.handle(*messages)
        self.assertEqual((self.stored()["at"], self.stored("V-002")["at"], len(self.notes())), (5, 6, 1))

    def test_a_note_that_the_queue_refuses_fails_the_batch(self):
        self.queue.send_message_batch = lambda **_: {"Failed": [{"Id": "0"}]}
        with self.assertRaises(RuntimeError):
            self.handle(b"nonsense")


if __name__ == "__main__":
    unittest.main()
