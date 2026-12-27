import json
import unittest

from standin import fleet, telemetry

NOW = 1_800_000_000_000


def read(message, topic=""):
    return fleet.read_message(json.dumps(message).encode() if not isinstance(message, bytes) else message, NOW, topic)


class Messages(unittest.TestCase):
    def test_telemetry_comes_through(self):
        self.assertEqual(read(telemetry()), telemetry())

    def test_other_kinds_come_through_unchecked(self):
        self.assertEqual(read({"kind": "something new"})["kind"], "something new")

    def test_what_cannot_be_read(self):
        for bad in (b"", b"{", b"\xff\xfe", b"[" * 100_000, b"9" * 5000, b"[]", b"7", b"null", b"{}", b'{"kind": 3}',
                    telemetry(vehicle="a/b"), telemetry(vehicle="#"), telemetry(vehicle=""), telemetry(vehicle=None), telemetry(vehicle="x" * 33),
                    telemetry(vehicle="V-001\n"), telemetry(at="1"), telemetry(at=True), telemetry(at=1.5), telemetry(at=0),
                    telemetry(at=10**400), telemetry(lat=91), telemetry(lat=10**400), telemetry(lon=None), telemetry(speed_kmh=-1),
                    telemetry(speed_kmh=float("nan")), telemetry(speed_kmh=float("inf")), telemetry(heading="north"),
                    telemetry(ignition=1), {"kind": "telemetry"}):
            with self.subTest(str(bad)[:60]), self.assertRaises(fleet.Unreadable):
                read(bad)

    def test_a_clock_that_runs_ahead_is_not_believed(self):
        read(telemetry(at=NOW + 60_000))
        with self.assertRaises(fleet.Unreadable):
            read(telemetry(at=NOW + 3_600_000))

    def test_a_vehicle_cannot_speak_for_another_one(self):
        read(telemetry(), "fleet/V-001/telemetry")
        read(telemetry(), "${topic()}")  # what Floci has for the partition key
        with self.assertRaises(fleet.Unreadable):
            read(telemetry(), "fleet/V-002/telemetry")

    def test_items_go_in_and_out_unchanged(self):
        fields = {"id": "a", "n": 3, "f": 1.5, "yes": True, "no": False, "text": ""}
        self.assertEqual(fleet.from_item(fleet.to_item({**fields, "nothing": None})), fields)

    def test_dynamodb_gets_no_number_that_it_refuses(self):
        self.assertEqual(fleet.to_item({"lat": 1e-200, "lon": -1e-200}), {"lat": {"N": "0.0"}, "lon": {"N": "0.0"}})


if __name__ == "__main__":
    unittest.main()
