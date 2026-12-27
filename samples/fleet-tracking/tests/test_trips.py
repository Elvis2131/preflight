import json
import threading
import unittest
from datetime import datetime, timezone

from standin import DynamoDB, Events, load, telemetry

ENVIRONMENT = {"TELEMETRY_STREAM": "stream", "POSITIONS_TABLE": "positions", "EVENT_BUS": "bus"}


def record(message):
    data = message if isinstance(message, bytes) else json.dumps(message).encode()
    return {"Data": data, "PartitionKey": "fleet/V-001/telemetry", "ApproximateArrivalTimestamp": datetime.now(timezone.utc)}


def drive(start=1_000_000):
    """A trip with a harsh braking."""
    speeds = 20, 50, 50, 10, 0
    return [record(telemetry(at=start + n * 1000, speed_kmh=speed, ignition=n < 4)) for n, speed in enumerate(speeds)]


class Trips(unittest.TestCase):
    def setUp(self):
        self.app = load("trips", {}, **ENVIRONMENT)
        self.table, self.bus, self.stop = DynamoDB(), Events(), threading.Event()
        self.start()

    def start(self):
        """What a restart does: everything in memory is gone."""
        self.trips = self.app.Trips(self.table, self.bus, self.stop)
        self.trips.stop.wait = lambda _: self.stop.is_set()  # no real waiting

    def take(self, records):
        for one in records:
            self.trips.take(one)

    def told(self):
        return [entry["DetailType"] for entry in self.bus.taken]

    def test_writes_the_trip_and_tells_what_happened(self):
        self.take(drive())
        self.assertEqual(self.told(), ["Trip started", "Harsh braking", "Trip ended"])
        entry = self.bus.taken[1]
        self.assertEqual((entry["Source"], entry["EventBusName"], entry["Time"].timestamp()), ("fleet.trips", "bus", 1003.0))
        self.assertEqual({k: json.loads(entry["Detail"])[k] for k in ("vehicle", "at", "from_kmh", "to_kmh")},
                         {"vehicle": "V-001", "at": 1_003_000, "from_kmh": 50, "to_kmh": 10})
        trip = self.table.stored("positions", "trip#V-001#1000000")
        self.assertEqual((trip["state"], trip["harsh_brakings"], trip["told"]), ("ended", 1, 3))
        self.assertEqual({id for _, id in self.table.items}, {"trip#V-001#1000000"})  # never the position itself

    def test_what_is_no_telemetry_is_left_alone(self):
        self.take([record(b"nonsense"), record({"kind": "command"}), record(telemetry("V-002"))])
        self.assertEqual(self.told(), [])

    def test_a_restart_tells_nothing_twice_and_forgets_nothing(self):
        for stopped_after in range(6):
            with self.subTest(stopped_after):
                self.setUp()
                self.take(drive()[:stopped_after])
                self.start()
                self.take(drive())
                self.assertEqual(self.told(), ["Trip started", "Harsh braking", "Trip ended"])

    def test_a_trip_whose_beginning_is_no_longer_in_the_stream_is_not_taken_for_another_one(self):
        for stopped_after in range(1, 6):
            for gone in range(1, 5):
                with self.subTest(stopped_after=stopped_after, gone=gone):
                    self.setUp()
                    self.take(drive()[:stopped_after])
                    self.trips.save_due(all_of_them=True)
                    self.start()
                    self.take(drive()[min(gone, stopped_after - 1):] + drive(2_000_000))
                    self.assertEqual(self.told(), ["Trip started", "Harsh braking", "Trip ended"] * 2)
                    self.assertEqual({id for _, id in self.table.items}, {"trip#V-001#1000000", "trip#V-001#2000000"})
                    trip = self.table.stored("positions", "trip#V-001#1000000")
                    self.assertEqual((trip["state"], trip["harsh_brakings"], trip["max_speed_kmh"], trip["told"]), ("ended", 1, 50, 3))

    def test_a_trip_that_ended_while_nobody_read_the_stream_is_ended(self):
        self.take(drive()[:2])
        self.trips.save_due(all_of_them=True)
        self.start()
        self.take(drive(2_000_000))
        self.assertEqual(self.told(), ["Trip started", "Trip ended", "Trip started", "Harsh braking", "Trip ended"])
        self.assertEqual(self.table.stored("positions", "trip#V-001#1000000")["ended_at"], 1_001_000)

    def test_reading_again_does_not_put_an_older_state_in_the_table(self):
        self.take(drive()[:3])
        self.trips.save_due(all_of_them=True)
        self.start()
        self.take(drive()[:1])
        self.assertEqual(self.table.stored("positions", "trip#V-001#1000000")["last_at"], 1_002_000)

    def test_waits_until_aws_takes_it(self):
        self.table.fails.update(put_item=3, get_item=2)
        self.bus.fails["put_events"] = 4
        self.bus.refuse = 2
        self.take(drive())
        self.assertEqual(self.told(), ["Trip started", "Harsh braking", "Trip ended"])

    def test_only_the_events_that_the_bus_refused_are_sent_again(self):
        self.take(drive()[:3])
        self.bus.refuse = 1
        self.take([record(telemetry(at=1_003_000, speed_kmh=0, ignition=False))])  # a harsh braking and the end in one
        self.assertEqual(self.told(), ["Trip started", "Trip ended", "Harsh braking"])

    def test_stops_while_it_waits(self):
        self.bus.fails["put_events"] = 10**6
        self.stop.set()
        with self.assertRaises(self.app.Stopped):
            self.take(drive())


if __name__ == "__main__":
    unittest.main()
