"""Finds trips, harsh braking and speeding in the positions of the vehicles. No AWS in here: positions go in, trips come out.

The answer depends only on the positions and their order, never on the clock of this computer. So reading the same part of the
stream again finds the same things again, which is what makes a restart safe (see app.py).

Only a position that is newer than the last one of its vehicle counts. A repeated one, or one that arrives after a newer one,
changes nothing: comparing it with the last one would find a braking that never was.
"""
import math

MOVING_KMH = 5            # a trip starts when the ignition is on and the vehicle is faster than this
SILENCE_MS = 15 * 60_000  # no position for longer than this ends a trip where the vehicle was last seen

# Two positions further apart than this say nothing about what happened between them.
NEIGHBOURS_MS = 5_000
# 12 km/h less within a second is 3.3 m/s2. Drivers who look ahead stay well under it.
BRAKING_KMH_PER_SECOND = 12
BRAKING_KMH = 15          # and at least this much in all, so that a wobble in the measured speed is no braking

SPEEDING_MS = 4_000       # too fast for this long, so that one wrong reading is no speeding


class Trip:
    def __init__(self, message):
        self.vehicle = message["vehicle"]
        self.started_at = message["at"]
        self.ended_at = None
        self.distance_km = 0.0
        self.max_speed_kmh = 0
        self.harsh_brakings = 0
        self.speedings = 0
        self.happened = 0  # how many events were found in this trip, its start and its end included
        self.last = message
        self.braking = False
        self.too_fast_since = None
        self.told_speeding = False

    @property
    def id(self):
        return f"trip#{self.vehicle}#{self.started_at}"

    def summary(self):
        return {
            "vehicle": self.vehicle, "started_at": self.started_at, "ended_at": self.ended_at, "last_at": self.last["at"],
            "state": "ended" if self.ended_at else "under way", "distance_km": round(self.distance_km, 2),
            "max_speed_kmh": round(self.max_speed_kmh, 1), "harsh_brakings": self.harsh_brakings, "speedings": self.speedings,
            "last_lat": self.last["lat"], "last_lon": self.last["lon"], "last_speed_kmh": self.last["speed_kmh"],
        }


class Driving:
    def __init__(self, limit_kmh):
        self.limit_kmh = limit_kmh
        self.last_at = {}   # vehicle -> time of its last position
        self.trips = {}     # vehicle -> the trip it is on
        self.ignored = 0    # positions that came twice or too late

    def resume(self, summary, happened):
        """Goes on after a trip that was found earlier, from its summary and the number of events it had. For a trip whose
        beginning can no longer be read: the rest of it alone would look like another trip."""
        vehicle, last_at = summary["vehicle"], summary["last_at"]
        self.last_at[vehicle] = last_at
        if summary["state"] == "under way":
            last = {"vehicle": vehicle, "at": last_at, "lat": summary["last_lat"], "lon": summary["last_lon"], "speed_kmh": summary["last_speed_kmh"]}
            trip = self.trips[vehicle] = Trip({**last, "at": summary["started_at"]})
            trip.last, trip.happened = last, happened
            for name in ("distance_km", "max_speed_kmh", "harsh_brakings", "speedings"):
                setattr(trip, name, summary[name])

    def position(self, message):
        """Takes one position. Returns the trips it changed, each with the events it caused: [(trip, [event, ...])]."""
        vehicle = message["vehicle"]
        if message["at"] <= self.last_at.get(vehicle, 0):
            self.ignored += 1
            return []
        self.last_at[vehicle] = message["at"]

        changed = []
        trip = self.trips.get(vehicle)
        if trip and message["at"] - trip.last["at"] > SILENCE_MS:
            changed.append((trip, [self._end(trip)]))
            trip = None
        if trip is None:
            if message["ignition"] and message["speed_kmh"] > MOVING_KMH:
                trip = self.trips[vehicle] = Trip(message)
                changed.append((trip, [self._event(trip, "Trip started")] + self._drive(trip, message)))
        else:
            events = self._drive(trip, message)
            if not message["ignition"]:
                events.append(self._end(trip))
            changed.append((trip, events))
        return changed

    def _drive(self, trip, message):
        events, before = [], trip.last
        took_ms = message["at"] - before["at"]
        trip.last = message
        trip.distance_km += distance_km(before, message)
        trip.max_speed_kmh = max(trip.max_speed_kmh, message["speed_kmh"])

        lost = before["speed_kmh"] - message["speed_kmh"]
        braking = 0 < took_ms <= NEIGHBOURS_MS and lost >= BRAKING_KMH and lost * 1000 / took_ms >= BRAKING_KMH_PER_SECOND
        if braking and not trip.braking:  # one braking can stretch over several positions
            trip.harsh_brakings += 1
            events.append(self._event(trip, "Harsh braking", from_kmh=before["speed_kmh"], to_kmh=message["speed_kmh"],
                                      seconds=took_ms / 1000))
        trip.braking = braking

        if message["speed_kmh"] <= self.limit_kmh:
            trip.too_fast_since, trip.told_speeding = None, False
        elif trip.too_fast_since is None or took_ms > NEIGHBOURS_MS:
            trip.too_fast_since = message["at"]
        elif not trip.told_speeding and message["at"] - trip.too_fast_since >= SPEEDING_MS:
            trip.told_speeding = True
            trip.speedings += 1
            events.append(self._event(trip, "Speeding", speed_kmh=message["speed_kmh"], limit_kmh=self.limit_kmh))
        return events

    def _end(self, trip):
        trip.ended_at = trip.last["at"]
        del self.trips[trip.vehicle]
        return self._event(trip, "Trip ended", minutes=round((trip.ended_at - trip.started_at) / 60_000, 1),
                           distance_km=round(trip.distance_km, 2), max_speed_kmh=trip.max_speed_kmh)

    @staticmethod
    def _event(trip, kind, **measured):
        trip.happened += 1
        where = {name: trip.last[name] for name in ("vehicle", "at", "lat", "lon")}
        return {"type": kind, "number": trip.happened, "detail": {**where, "trip_started_at": trip.started_at, **measured}}


def distance_km(a, b):
    """As the crow flies between two positions, on a globe with the mean radius of the Earth."""
    lat1, lat2 = math.radians(a["lat"]), math.radians(b["lat"])
    half = (math.sin((lat2 - lat1) / 2) ** 2
            + math.cos(lat1) * math.cos(lat2) * math.sin(math.radians(b["lon"] - a["lon"]) / 2) ** 2)
    return 2 * 6371 * math.asin(math.sqrt(min(1, half)))
