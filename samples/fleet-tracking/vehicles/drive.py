"""Vehicles that drive around a city and talk to IoT Core as real ones do. Stops, with everybody parked, on SIGTERM.

Now and then one brakes hard, drives too fast, loses its signal in a tunnel and sends its positions afterwards, or sends a
message that nobody can read.
"""
import argparse
import os
import random
import time

import fleet
import floci
from city import Car
from unit import Unit

TELEMETRY_EVERY = 2  # seconds


class Vehicle:
    def __init__(self, name, luck):
        self.name, self.luck = name, luck
        self.car = Car(luck)
        self.unit = Unit(name, on_command=self.told)
        self.to_do = []         # commands and the tick at which each one is done
        self.no_signal = 0      # ticks of it left
        self.ticks = luck.randrange(TELEMETRY_EVERY)
        self.next_incident = luck.randint(20, 80)

    def told(self, command):
        self.to_do.append((command, self.ticks + 1))

    def tick(self):
        """One second in the life of the vehicle."""
        self.ticks += 1
        self.car.drive(1)
        self.next_incident -= 1
        if self.next_incident <= 0 and self.car.speed > 9:
            self.incident()
            self.next_incident = self.luck.randint(60, 180)
        if self.no_signal:
            self.no_signal -= 1
            if not self.no_signal:
                self.unit.connect()
        asked = [command for command, when in self.to_do if when <= self.ticks]
        self.to_do = [(command, when) for command, when in self.to_do if when > self.ticks]
        if self.ticks % TELEMETRY_EVERY == 0 or any(command["action"] == "report_position" for command in asked):
            self.report()
        for command in asked:
            self.unit.answer(command["id"])

    def report(self):
        self.unit.send("telemetry", self.car.telemetry(self.name, fleet.now_ms()))

    def incident(self):
        what = self.luck.choices(["braking", "too fast", "tunnel", "nonsense"], [4, 3, 2, 1])[0]
        if what == "braking":
            self.car.hard_brake = 2
        elif what == "too fast":
            self.car.too_fast = 16
        elif what == "tunnel":
            self.no_signal = self.luck.randint(20, 40)
            self.unit.lose_signal()
        else:
            self.unit.send("telemetry", '{"kind": "telemetry", "vehicle": ')  # cut off on the way
        fleet.log("something happens", vehicle=self.name, what=what)

    def pull_over(self):
        """One second of it. Says whether the vehicle stands."""
        if self.no_signal:
            self.no_signal = 0
            self.unit.connect()
        if self.car.ignition:
            self.car.pull_over(1)
            self.report()
        return not self.car.ignition


def main():
    asked = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    asked.add_argument("--vehicles", type=int, default=6, help="how many (default 6, at most 100)")
    many = asked.parse_args().vehicles
    if not 1 <= many <= 100:
        asked.error("--vehicles has to be from 1 to 100")
    stop = fleet.stop_when_told()
    try:
        streams = floci.wired("kinesis", "streamName")
    except Exception as error:
        raise SystemExit(f"Floci does not answer as it should ({fleet.cause(error)}). Is it running, and is this its address: "
                         f"{os.environ.get('AWS_ENDPOINT_URL')}") from None
    if not streams:
        raise SystemExit("IoT Core has no rule that writes to a stream here. Is the design built? Is the Region the right one?")
    vehicles = [Vehicle(f"V-{n:03}", random.Random()) for n in range(1, many + 1)]
    floci.CommandRelay({vehicle.name for vehicle in vehicles}, streams, stop).start()
    for vehicle in vehicles:
        vehicle.unit.connect()
    fleet.log("the vehicles are driving", vehicles=many)
    while not stop.wait(1):
        for vehicle in vehicles:
            vehicle.tick()
    while not all([vehicle.pull_over() for vehicle in vehicles]):  # ten seconds at the most
        time.sleep(1)
    for vehicle in vehicles:
        vehicle.unit.close()
    fleet.log("the vehicles are parked")


if __name__ == "__main__":
    main()
