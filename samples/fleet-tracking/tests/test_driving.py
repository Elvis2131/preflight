import random
import unittest

from standin import telemetry

from city import Car
from driving import Driving

SECOND = 1000


class Drives(unittest.TestCase):
    def setUp(self):
        self.driving, self.at = Driving(limit_kmh=80), 1_000_000

    def drive(self, *speeds, every=1, **other):
        """Positions with these speeds, some seconds apart. Returns the kinds of events they caused."""
        found = []
        for speed in speeds:
            self.at += int(every * SECOND)
            found += self.take(telemetry(at=self.at, speed_kmh=speed, **other))
        return found

    def take(self, message):
        self.changed = self.driving.position(message)
        return [event["type"] for _, events in self.changed for event in events]

    def test_a_trip_from_the_first_move_to_the_end_of_the_ignition(self):
        self.assertEqual(self.drive(0, 3), [])
        self.assertEqual(self.drive(20), ["Trip started"])
        started = self.at
        self.assertEqual(self.drive(30, 40, lat=53.351), [])
        self.assertEqual(self.drive(30, 20, 10, 0), [])  # waiting at a red light is no end
        self.assertEqual(self.drive(0, ignition=False), ["Trip ended"])
        (trip, _), = self.changed
        self.assertEqual((trip.id, trip.started_at, trip.ended_at), (f"trip#V-001#{started}", started, self.at))
        self.assertEqual((trip.summary()["state"], trip.max_speed_kmh, trip.harsh_brakings), ("ended", 40, 0))
        self.assertAlmostEqual(trip.distance_km, 0.222, places=2)  # there and back
        self.assertEqual(self.drive(0, ignition=False), [])

    def test_harsh_braking_is_found_once_however_long_it_takes(self):
        self.drive(80)
        self.assertEqual(self.drive(60, 40, 20, 0), ["Harsh braking"])
        self.assertEqual(self.drive(30, 50, 20), ["Harsh braking"])
        measured = self.changed[0][1][0]["detail"]
        self.assertEqual((measured["from_kmh"], measured["to_kmh"], measured["seconds"], measured["at"]), (50, 20, 1.0, self.at))

    def test_what_is_no_harsh_braking(self):
        self.drive(50)
        self.assertEqual(self.drive(40, 30, 20, 10, 0), [])   # 10 km/h a second
        self.drive(50)
        self.assertEqual(self.drive(10, every=30), [])        # nobody knows what happened in these 30 seconds
        self.drive(20)
        self.assertEqual(self.drive(12, every=0.1), [])       # a wobble in the measured speed

    def test_late_and_repeated_positions_make_no_events(self):
        self.drive(50, 50, 50)
        for late in (0, 1, 1500, 3000):
            self.assertEqual(self.take(telemetry(at=self.at - late, speed_kmh=0, ignition=False)), [])
        self.assertEqual(self.driving.ignored, 4)
        self.assertEqual(self.drive(50), [])

    def test_speeding_needs_more_than_one_reading_and_is_found_once(self):
        self.drive(70)
        self.assertEqual(self.drive(90, 80, 90, 90), [])
        self.assertEqual(self.drive(95, 95, 95, 95, 95), ["Speeding"])
        self.assertEqual(self.drive(85, 78), [])
        self.assertEqual(self.drive(81, 82, 83, 84, 85), ["Speeding"])

    def test_no_signal_between_two_fast_positions_is_no_speeding(self):
        self.drive(95)
        self.assertEqual(self.drive(95, every=60), [])

    def test_a_long_silence_ends_the_trip_where_it_was_last_seen(self):
        self.drive(40, 50)
        last = self.at
        self.assertEqual(self.drive(40, every=3600), ["Trip ended", "Trip started"])
        self.assertEqual(self.changed[0][0].ended_at, last)

    def test_vehicles_do_not_mix(self):
        self.drive(80)
        self.assertEqual(self.take(telemetry("V-002", at=self.at + 1000, speed_kmh=10)), ["Trip started"])

    def test_the_same_positions_give_the_same_events(self):
        def found():
            luck, driving, all_of_them = random.Random(1), Driving(80), []
            for n in range(5000):
                message = telemetry(at=1000 + n * 1000 + luck.randint(-3000, 3000), speed_kmh=luck.randint(0, 120), ignition=luck.random() < .98)
                all_of_them += [event for _, events in driving.position(message) for event in events]
            return all_of_them
        self.assertGreater(len(found()), 100)
        self.assertEqual(found(), found())


class MadeUpCity(unittest.TestCase):
    """The vehicles of the sample drive so that only what they do on purpose is found."""

    def drive(self, seed, act=lambda car, second: None):
        car, driving, found = Car(random.Random(seed)), Driving(80), []
        for second in range(1200):
            act(car, second)
            car.drive(1)
            if second % 2 == 0:
                found += [event["type"] for _, events in driving.position(car.telemetry("V-001", 1000 + second * 1000)) for event in events]
        return found

    def test_calm_driving_finds_trips_and_nothing_else(self):
        for seed in range(30):
            found = self.drive(seed)
            self.assertEqual(set(found), {"Trip started", "Trip ended"}, seed)

    def test_pulling_over_is_calm_and_takes_ten_seconds_at_most(self):
        for seed in range(30):
            car, driving, found = Car(random.Random(seed)), Driving(200), []
            for second in range(100 + seed * 7):
                car.too_fast = seed % 2
                car.drive(1)
                driving.position(car.telemetry("V-001", 1000 + second * 1000))
            waited = 0
            while car.ignition:
                car.pull_over(1)
                waited += 1
                found += [event["type"] for _, events in driving.position(car.telemetry("V-001", 1000 + (second + waited) * 1000)) for event in events]
            self.assertLessEqual(waited, 10)
            self.assertIn(found, ([], ["Trip ended"]), seed)

    def test_what_they_do_on_purpose_is_found(self):
        def act(car, second):
            if second in (200, 600) and car.speed > 11:
                car.hard_brake = 2
            if second == 900:
                car.too_fast = 16
        found = [kind for seed in range(30) for kind in self.drive(seed, act)]
        self.assertGreater(found.count("Harsh braking"), 20)
        self.assertGreater(found.count("Speeding"), 8)


if __name__ == "__main__":
    unittest.main()
