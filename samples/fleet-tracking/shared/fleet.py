"""What all parts of the fleet tracking sample share: the messages, the items in the tables, the clients for AWS, the log.

A message is JSON on a topic of its vehicle:

    fleet/<vehicle>/telemetry  {"kind": "telemetry", "vehicle": "V-001", "at": ms, "lat": .., "lon": ..,
                                "speed_kmh": .., "heading": .., "ignition": true}
    fleet/<vehicle>/commands   {"kind": "command", "id": "<uuid>", "vehicle": "V-001", "action": "..",
                                "issued_at": ms, "expires_at": ms}
    fleet/<vehicle>/answers    {"kind": "answer", "id": "<id of the command>", "vehicle": "V-001", "at": ms, "result": "done"}

Times are milliseconds since 1970. "at" is the clock of the vehicle, not the time at which the message arrived.
"""
import json
import os
import re
import signal
import sys
import threading
import time

# What a vehicle can be asked to do. A part never passes on anything that is not in this list.
ACTIONS = {
    "report_position": "Report position",
    "flash_lights": "Flash the lights",
    "lock_doors": "Lock the doors",
}

# A vehicle whose clock runs ahead further than this is not believed. One position from next year would otherwise stay the
# newest one for a year.
CLOCK_AHEAD_MS = 10 * 60 * 1000

VEHICLE = re.compile(r"[A-Za-z0-9][A-Za-z0-9_-]{0,31}")
NUMBER = re.compile(r"[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}")
TOPIC = re.compile(r"fleet/([^/]+)/(telemetry|commands|answers)")


class Unreadable(Exception):
    """A message that no part can use. The text says why, without repeating what is in the message."""


def now_ms():
    return time.time_ns() // 1_000_000


# --- Messages -----------------------------------------------------------------------------------------------------------

def read_message(data, arrived_ms, topic=""):
    """The message in the bytes of a record, or Unreadable. Only telemetry is checked to the last field: the parts that use
    commands and answers check those themselves.

    topic is the partition key of the record. The rule of IoT Core takes the topic for it, and a vehicle may only use its own
    topics, so a message that says it is from another vehicle is not believed.
    """
    try:
        message = json.loads(data.decode("utf-8"))
    except (ValueError, RecursionError):
        raise Unreadable("it is not JSON") from None
    if not isinstance(message, dict):
        raise Unreadable("it is not a JSON object")
    if not isinstance(message.get("kind"), str):
        raise Unreadable("it does not say what kind of message it is")
    if message["kind"] == "telemetry":
        _check_telemetry(message, arrived_ms)
        named = TOPIC.fullmatch(topic)
        if named and named[1] != message["vehicle"]:
            raise Unreadable("it came in on the topic of another vehicle")
    return message


def _check_telemetry(message, arrived_ms):
    _check_vehicle(message)
    _check_time(message, "at")
    if message["at"] > arrived_ms + CLOCK_AHEAD_MS:
        raise Unreadable("its time lies in the future")
    for name, lowest, highest in (("lat", -90, 90), ("lon", -180, 180), ("speed_kmh", 0, 400), ("heading", 0, 360)):
        value = message.get(name)
        if not is_number(value) or not lowest <= value <= highest:
            raise Unreadable(f"{name} is missing or is no number from {lowest} to {highest}")
    if not isinstance(message.get("ignition"), bool):
        raise Unreadable("ignition is missing or is not true or false")


def check_command(message):
    """Raises Unreadable unless this is a command that may be sent to a vehicle."""
    if not isinstance(message, dict) or message.get("kind") != "command":
        raise Unreadable("it is not a command")
    _check_vehicle(message)
    _check_id(message)
    if message.get("action") not in tuple(ACTIONS):
        raise Unreadable("its action is not one of the known ones")
    _check_time(message, "issued_at")
    _check_time(message, "expires_at")
    return message


def check_answer(message):
    """Raises Unreadable unless this is the answer of a vehicle to a command."""
    if not isinstance(message, dict) or message.get("kind") != "answer":
        raise Unreadable("it is not an answer")
    _check_vehicle(message)
    _check_id(message)
    _check_time(message, "at")
    if not isinstance(message.get("result"), str) or not 0 < len(message["result"]) <= 100:
        raise Unreadable("it has no result")
    return message


def _check_vehicle(message):
    if not is_vehicle(message.get("vehicle")):
        raise Unreadable("vehicle is missing or is not a name of letters, digits, - and _")


def _check_id(message):
    if not isinstance(message.get("id"), str) or not NUMBER.fullmatch(message["id"]):
        raise Unreadable("id is missing or is not a UUID")


def _check_time(message, name):
    value = message.get(name)
    if not isinstance(value, int) or isinstance(value, bool) or not 0 < value < 10**14:
        raise Unreadable(f"{name} is missing or is not a time in milliseconds")


def is_number(value):
    """No true or false, no NaN, no infinity, and nothing with hundreds of digits: JSON lets all of these through."""
    return isinstance(value, (int, float)) and not isinstance(value, bool) and abs(value) < 1e15


def is_vehicle(value):
    return isinstance(value, str) and VEHICLE.fullmatch(value) is not None


# --- Items in DynamoDB --------------------------------------------------------------------------------------------------

def to_item(fields):
    """A dict of text, numbers and true/false as DynamoDB takes it. A field that is None is left out."""
    item = {}
    for name, value in fields.items():
        if isinstance(value, bool):
            item[name] = {"BOOL": value}
        elif isinstance(value, float):
            # Six digits after the point are 11 cm on a map. DynamoDB refuses a number such as 1e-200.
            item[name] = {"N": repr(round(value, 6) + 0.0)}
        elif isinstance(value, int):
            item[name] = {"N": str(value)}
        elif value is not None:
            item[name] = {"S": str(value)}
    return item


def from_item(item):
    """The same dict again from what DynamoDB gives back."""
    fields = {}
    for name, value in item.items():
        (kind, inner), = value.items()
        if kind == "N":
            inner = float(inner) if set(inner) & set(".eE") else int(inner)
        fields[name] = inner
    return fields


# --- AWS, the log, and stopping -----------------------------------------------------------------------------------------

def client(service):
    """A client for one AWS service, made once and used for the life of the process.

    Every call gives up after a few seconds and is tried three times in all. boto3 finds the address and the keys itself: on AWS
    those of the service and of the role, in the local copy AWS_ENDPOINT_URL and dummy keys. Nothing here names an address.
    """
    import boto3  # here and not above, so that the tests need no boto3
    from botocore.config import Config

    # boto3 looks for the Region in AWS_DEFAULT_REGION only, and a container may have just AWS_REGION, like the other libraries.
    return boto3.client(service, region_name=os.environ.get("AWS_REGION"), config=Config(
        connect_timeout=2, read_timeout=5, retries={"mode": "standard", "total_max_attempts": 3}, max_pool_connections=25))


def log(message, **facts):
    """One line of JSON. Never put a position, a name or the text of a message in it: where people drove is personal data."""
    print(json.dumps({"time": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "message": message, **facts}), flush=True)


def cause(error):
    """What went wrong, short enough for the log: the kind of the error and, for one of AWS, its code."""
    answer = getattr(error, "response", None)
    code = answer.get("Error", {}).get("Code") if isinstance(answer, dict) else None
    return f"{type(error).__name__}: {code}" if code else type(error).__name__


def stop_when_told():
    """An event that is set when the container is asked to stop."""
    stop = threading.Event()
    for number in (signal.SIGTERM, signal.SIGINT):
        signal.signal(number, lambda *_: stop.set())
    return stop


def needs(environment, *names):
    """The values of these variables, or an end with a sentence that names the ones that are missing."""
    missing = [name for name in names if not environment.get(name)]
    if missing:
        sys.exit("Missing in the environment: " + ", ".join(missing) + ". The README says which part needs what.")
    return [environment[name] for name in names]
