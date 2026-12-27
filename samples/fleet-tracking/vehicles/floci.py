"""What Floci 2.2.0 leaves out, and this puts in its place so that commands reach the vehicles in the local copy.

On AWS a message that the command sender publishes through the API of IoT Core goes to the rules and to the vehicles that listen
over MQTT. Floci passes it to the rules only. (Tried on 2026-12-27: IotDataController.publish runs the rules and never calls
the MQTT broker.) The rule of the design puts every message in the telemetry stream, so this reads the commands there and hands
each one to the connection of its vehicle, with another call of the same API that does reach it (SendDirectMessage).

The vehicles do not know the difference: the command comes over MQTT, on its own topic. When Floci delivers it itself one day,
a vehicle gets it twice, which it has to stand anyway. On AWS none of this is needed.
"""
import json
import threading

import fleet
from stream import StreamAway, StreamReader, arrived_ms


def wired(kind, field):
    """The streams or queues that the rules of IoT Core pass messages on to, such as wired("kinesis", "streamName")."""
    iot, found, more = fleet.client("iot"), [], {}
    while True:
        answer = iot.list_topic_rules(**more)
        for rule in answer.get("rules", []):
            for action in iot.get_topic_rule(ruleName=rule["ruleName"])["rule"]["actions"]:
                if kind in action and action[kind][field] not in found:
                    found.append(action[kind][field])
        if not answer.get("nextToken"):
            return found
        more = {"nextToken": answer["nextToken"]}


class CommandRelay(threading.Thread):
    def __init__(self, vehicles, streams, stop):
        """vehicles are the names of the vehicles of this program; other commands are left alone."""
        super().__init__(daemon=True)
        self.vehicles, self.stop = vehicles, stop
        self.iot = fleet.client("iot-data")
        self.readers = [StreamReader(fleet.client("kinesis"), stream, ShardIteratorType="LATEST") for stream in streams]
        self.waiting = {}  # id -> a command whose vehicle was not there yet
        self.ready = threading.Event()

    def run(self):
        while not self.stop.is_set():
            for reader in self.readers:
                try:
                    for record in reader.read():
                        self._look(record)
                    self.ready.set()
                except StreamAway as error:
                    fleet.log("the stream cannot be read, trying again", error=str(error))
            for command in list(self.waiting.values()):
                self._pass_on(command)
            self.stop.wait(1)

    def _look(self, record):
        try:
            command = fleet.check_command(fleet.read_message(record["Data"], arrived_ms(record)))
        except fleet.Unreadable:
            return
        if command["vehicle"] in self.vehicles:
            self.waiting[command["id"]] = command

    def _pass_on(self, command):
        try:
            if command["expires_at"] > fleet.now_ms():
                self.iot.send_direct_message(clientId=command["vehicle"], topic=f"fleet/{command['vehicle']}/commands",
                                             payload=json.dumps(command).encode())
            del self.waiting[command["id"]]
        except self.iot.exceptions.ResourceNotFoundException:
            pass  # no signal. IoT Core would keep the command as well, until it expires
        except Exception as error:
            fleet.log("a command could not be passed on, trying again", error=fleet.cause(error))
