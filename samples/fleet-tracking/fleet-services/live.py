"""What the live map shows, kept in memory: the last position of each vehicle, its trail, and what became of each command.

It is filled from the telemetry stream. Several requests are answered at the same time, so everything goes through one lock.
"""
import bisect
import threading

import fleet

TRAIL = 60                 # positions
NO_SIGNAL_MS = 15_000      # a vehicle that drives and says nothing for this long has no signal
COMMANDS_KEPT = 500


class Live:
    def __init__(self):
        self.lock = threading.Lock()
        self.positions = {}  # vehicle -> its newest position
        self.trails = {}     # vehicle -> its last positions, in the order in which it measured them
        self.commands = {}   # id -> the command and what is known about it, in the order in which they were given

    def take(self, message):
        """Takes one message from the stream. Those of another kind, and those that make no sense, are left alone."""
        if message["kind"] == "telemetry":
            self.take_position(message)
        elif message["kind"] == "command":
            self.take_command(fleet.check_command(message))
        elif message["kind"] == "answer":
            self.take_answer(fleet.check_answer(message))

    def take_position(self, message):
        with self.lock:
            vehicle, at = message["vehicle"], message["at"]
            known = self.positions.get(vehicle)
            if known is None or at > known["at"]:
                self.positions[vehicle] = message
            # A position that arrives late still belongs in the trail: it fills the gap that the tunnel left.
            trail = self.trails.setdefault(vehicle, [])
            point = (at, message["lat"], message["lon"])
            place = bisect.bisect_left(trail, point)
            if place == len(trail) or trail[place] != point:
                trail.insert(place, point)
                del trail[:-TRAIL]

    def asked(self, command):
        """A command that was put in the queue here."""
        self._remember(command, "waiting")

    def take_command(self, command):
        """A command that came by in the stream: the command sender has published it."""
        self._remember(command, "sent")

    def _remember(self, command, state):
        with self.lock:
            known = self.commands.setdefault(command["id"], {
                **{name: command[name] for name in ("id", "vehicle", "action", "issued_at", "expires_at")},
                "state": state, "answered_at": None, "result": None})
            if known["state"] == "waiting":
                known["state"] = state
            while len(self.commands) > COMMANDS_KEPT:
                del self.commands[next(iter(self.commands))]

    def take_answer(self, answer):
        with self.lock:
            command = self.commands.get(answer["id"])
            # An answer comes twice when the command did. The first one counts.
            if command and command["vehicle"] == answer["vehicle"] and command["state"] != "answered":
                command.update(state="answered", answered_at=answer["at"], result=answer["result"])

    def vehicles(self, now):
        with self.lock:
            return [self._shown(vehicle, now) for vehicle in sorted(self.positions)]

    def vehicle(self, vehicle, now):
        """One vehicle with its latest commands, or None when nothing was ever heard of it."""
        with self.lock:
            if vehicle not in self.positions:
                return None
            commands = [self._command(command, now) for command in self.commands.values() if command["vehicle"] == vehicle]
            return {**self._shown(vehicle, now), "commands": commands[:-6:-1]}

    def _shown(self, vehicle, now):
        position = self.positions[vehicle]
        if not position["ignition"]:
            state = "parked"
        elif now - position["at"] > NO_SIGNAL_MS:
            state = "no signal"
        else:
            state = "driving" if position["speed_kmh"] > 0 else "standing"
        return {**{name: position[name] for name in ("vehicle", "at", "lat", "lon", "speed_kmh", "heading", "ignition")},
                "state": state, "trail": self.trails.get(vehicle, [])[:]}

    @staticmethod
    def _command(command, now):
        late = command["state"] != "answered" and now > command["expires_at"]
        return {**command, "state": "no answer" if late else command["state"]}
