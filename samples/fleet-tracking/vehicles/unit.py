"""The unit in a vehicle: it sends positions over MQTT, listens for commands, and answers them.

QoS 1 throughout. While there is no signal the messages wait in the unit and go out in the same order afterwards.
"""
import json
import os
import threading
import urllib.parse

import paho.mqtt.client as mqtt

import fleet


class Unit:
    def __init__(self, vehicle, on_command):
        """on_command is called with every new command, on the thread of MQTT. It answers with answer()."""
        self.vehicle, self.on_command = vehicle, on_command
        self.answered = {}  # id of a command -> its result, None until it is done
        self.last = None    # the last message that was sent
        self.listening = threading.Event()
        self.lock = threading.Lock()
        address = urllib.parse.urlsplit(os.environ["AWS_ENDPOINT_URL"])
        self.host, self.port = address.hostname, address.port or (443 if address.scheme == "https" else 80)
        # The name of the vehicle is its client id, and clean_session=False a session that outlives a lost connection.
        self.client = mqtt.Client(mqtt.CallbackAPIVersion.VERSION2, client_id=vehicle, clean_session=False, transport="websockets")
        self.client.ws_set_options(path="/mqtt")
        if address.scheme == "https":
            self.client.tls_set()
        self.client.max_queued_messages_set(2000)  # the oldest ones are kept, as on a disk that is full
        self.client.on_connect = self._connected
        self.client.on_subscribe = lambda *_: self.listening.set()
        self.client.on_message = self._message

    def connect(self):
        self.client.connect_async(self.host, self.port, keepalive=30)
        self.client.loop_start()

    def lose_signal(self):
        """Until the next connect(), which sends what was waiting."""
        self.listening.clear()
        self.client.disconnect()
        self.client.loop_stop()

    def close(self, seconds=3):
        """Gives the last messages a moment, then hangs up."""
        if self.last:
            try:
                self.last.wait_for_publish(seconds)
            except (RuntimeError, ValueError):
                pass
        self.lose_signal()

    def send(self, kind, message):
        """kind is the last part of the topic. message is a dict, or text for something that is no JSON."""
        data = message if isinstance(message, str) else json.dumps(message)
        self.last = self.client.publish(f"fleet/{self.vehicle}/{kind}", data, qos=1)

    def answer(self, command_id, result="done"):
        with self.lock:
            self.answered[command_id] = result
        self.send("answers", {"kind": "answer", "id": command_id, "vehicle": self.vehicle, "at": fleet.now_ms(), "result": result})

    def _connected(self, client, _data, _flags, reason, _properties):
        if not reason.is_failure:
            client.subscribe(f"fleet/{self.vehicle}/commands", qos=1)

    def _message(self, _client, _data, message):
        try:
            command = fleet.check_command(json.loads(message.payload))
        except (ValueError, RecursionError, fleet.Unreadable):
            return
        if command["vehicle"] != self.vehicle or command["expires_at"] < fleet.now_ms():
            return
        with self.lock:
            new = command["id"] not in self.answered
            result = self.answered.setdefault(command["id"], None)
        if new:
            self.on_command(command)
        elif result:  # it came twice: do it once, but answer again, in case the first answer was lost
            self.answer(command["id"], result)
