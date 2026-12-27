import json
import unittest

from standin import DynamoDB, Failing, Recorder, load

BRAKING = {"vehicle": "V-001", "at": 5, "lat": 53.3, "lon": -6.2, "from_kmh": 50, "to_kmh": 12.4, "seconds": 1.001}


def event(kind="Harsh braking", detail=BRAKING, id="e-1", **other):
    return json.dumps({"id": id, "source": "fleet.trips", "detail-type": kind, "detail": detail, **other})


def batch(*bodies):
    return {"Records": [{"messageId": f"m-{n}", "body": body} for n, body in enumerate(bodies)]}


class AlertHandler(unittest.TestCase):
    def setUp(self):
        self.table, self.topic = DynamoDB(), Recorder()
        self.app = load("alert-handler", {"dynamodb": self.table, "sns": self.topic}, ALERTS_TABLE="alerts", ALERTS_TOPIC_ARN="topic")

    def handle(self, *bodies):
        return self.app.handler(batch(*bodies), None)

    def test_stores_the_alert_and_tells_people(self):
        self.handle(event())
        stored = self.table.stored("alerts", "alert#e-1")
        self.assertEqual({k: stored[k] for k in ("type", "state", *BRAKING)}, {"type": "Harsh braking", "state": "sent", **BRAKING})
        self.assertEqual([(m["TopicArn"], m["Subject"], m["Message"]) for m in self.topic.sent], [
            ("topic", "Harsh braking", "V-001 braked hard: from 50 to 12 km/h in 1.0 seconds. The live map shows where.")])

    def test_speeding(self):
        self.handle(event("Speeding", {"vehicle": "V-001", "at": 5, "lat": 1, "lon": 2, "speed_kmh": 97.2, "limit_kmh": 80}))
        self.assertIn("V-001 drives 97 km/h where 80 is allowed.", self.topic.sent[0]["Message"])

    def test_the_same_event_again_does_nothing(self):
        self.handle(event())
        self.handle(event(), event())
        self.assertEqual((len(self.table.items), len(self.topic.sent)), (1, 1))

    def test_events_that_are_no_alert_are_left_alone(self):
        self.handle(event("Trip started", {}), event("Trip ended"), event("Location Geofence Event"))
        self.assertEqual((self.table.items, self.topic.sent), ({}, []))

    def test_people_are_told_when_it_stopped_half_way(self):
        for call in ("put_item", "publish", "update_item"):
            with self.subTest(call):
                self.setUp()
                self.table.fails[call] = self.topic.fails[call] = 1
                with self.assertRaises(Failing):
                    self.handle(event())
                self.handle(event())
                # Told once more only when the first message was already out.
                self.assertEqual(len(self.topic.sent), 2 if call == "update_item" else 1)
                self.assertEqual(self.table.stored("alerts", "alert#e-1")["state"], "sent")

    def test_an_unreadable_message_fails_after_the_others_are_done(self):
        for bad in ("nonsense", "[]", "{}", event(id=None), event(id="a#b"), event(detail=None), event(detail={**BRAKING, "vehicle": "a b"}),
                    event(detail={**BRAKING, "seconds": "1"}), event(detail={**BRAKING, "lat": 10**400})):
            with self.subTest(bad[:60]):
                self.setUp()
                with self.assertRaisesRegex(RuntimeError, "1 of 2 .* m-0$"):
                    self.handle(bad, event())
                self.assertEqual(len(self.topic.sent), 1)


if __name__ == "__main__":
    unittest.main()
