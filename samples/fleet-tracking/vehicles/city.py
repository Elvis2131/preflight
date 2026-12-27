"""A made-up city for the vehicles: a grid of streets, turned a little, over the middle of Dublin. And how a vehicle drives in it."""
import math

CENTRE = (53.3498, -6.2603)
BLOCKS = 12           # crossings on each side
BLOCK = 260           # metres between two crossings
TURNED = math.radians(24)
METRES_PER_DEGREE = 111_320


def position(x, y):
    """Metres east and north on the grid as latitude and longitude."""
    east = x * math.cos(TURNED) - y * math.sin(TURNED)
    north = x * math.sin(TURNED) + y * math.cos(TURNED)
    return CENTRE[0] + north / METRES_PER_DEGREE, CENTRE[1] + east / (METRES_PER_DEGREE * math.cos(math.radians(CENTRE[0])))


class Car:
    """One vehicle: drives from crossing to crossing to a place it chose, parks there, and drives on after a while."""

    def __init__(self, random):
        self.random = random
        self.here = (random.randrange(BLOCKS), random.randrange(BLOCKS))
        self.route = []
        self.along = 0.0       # metres from the last crossing
        self.speed = 0.0       # metres a second
        self.heading = 0.0
        self.stands = False    # pulled over, somewhere on its way
        self.usual = 12.0      # metres a second, another one after each crossing
        self.parked_for = random.uniform(0, 12)
        self.hard_brake = 0.0  # seconds of it left
        self.too_fast = 0.0    # seconds of it left

    @property
    def ignition(self):
        return bool(self.route) and not self.stands

    def choose_route(self):
        x, y = self.here
        while abs(x - self.here[0]) + abs(y - self.here[1]) < 7:
            x, y = self.random.randrange(BLOCKS), self.random.randrange(BLOCKS)
        steps = [("x", 1 if x > self.here[0] else -1)] * abs(x - self.here[0]), [("y", 1 if y > self.here[1] else -1)] * abs(y - self.here[1])
        first, second = steps if self.random.random() < 0.5 else steps[::-1]
        turn = self.random.randint(0, len(first))  # one way round, then the other, then the rest
        at = self.here
        for axis, step in first[:turn] + second + first[turn:]:
            at = (at[0] + step, at[1]) if axis == "x" else (at[0], at[1] + step)
            self.route.append(at)

    def drive(self, seconds):
        if not self.route:
            self.parked_for -= seconds
            if self.parked_for <= 0:
                self.choose_route()
            return
        ahead, after = self.route[0], self.route[1] if len(self.route) > 1 else None
        straight = after and (after[0] - ahead[0], after[1] - ahead[1]) == (ahead[0] - self.here[0], ahead[1] - self.here[1])
        left = BLOCK - self.along
        if self.hard_brake > 0:
            self.hard_brake -= seconds
            self.speed = max(1.0, self.speed - 7.5 * seconds)
        else:
            most = 27.0 if self.too_fast > 0 else self.usual
            if not after or not straight and self.too_fast <= 0:  # slow enough for the stop at the end, or for the corner
                most = min(most, math.sqrt((25 if after else 1) + 2 * 1.6 * max(0, left - 6)))
            self.too_fast -= seconds
            change = max(-2.2 * seconds, min(1.8 * seconds, most - self.speed))
            self.speed = max(1.0, self.speed + change)
        self.along += self.speed * seconds
        if self.along >= BLOCK:
            self.along = self.along - BLOCK if after else 0.0
            self.here = self.route.pop(0)
            self.usual = self.random.uniform(9.5, 13.8)
        if not self.route:
            self.speed, self.parked_for = 0.0, self.random.uniform(15, 45)
        else:
            step = (self.route[0][0] - self.here[0], self.route[0][1] - self.here[1])
            self.heading = (90 - math.degrees(math.atan2(step[1], step[0]) + TURNED)) % 360

    def pull_over(self, seconds):
        """Slows down as quickly as can be done without a harsh braking, and switches the engine off when it stands."""
        self.speed = max(0.0, self.speed - 2.9 * seconds)
        self.along = min(BLOCK, self.along + self.speed * seconds)
        self.stands = self.speed == 0

    def telemetry(self, vehicle, at):
        x, y = self.here
        if self.route:
            share = self.along / BLOCK
            x, y = x + (self.route[0][0] - x) * share, y + (self.route[0][1] - y) * share
        middle = (BLOCKS - 1) / 2
        lat, lon = position((x - middle) * BLOCK, (y - middle) * BLOCK)
        return {"kind": "telemetry", "vehicle": vehicle, "at": at, "lat": round(lat, 6), "lon": round(lon, 6),
                "speed_kmh": round(self.speed * 3.6, 1), "heading": round(self.heading, 1), "ignition": self.ignition}
