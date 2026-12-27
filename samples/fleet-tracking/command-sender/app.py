"""The command sender: sends the commands of the dispatchers to the vehicles, through IoT Core.

A Lambda function that the commands queue starts. It publishes each command to the topic of its vehicle with QoS 1: IoT Core
keeps it for a vehicle that has no signal and delivers it at least once. A command can arrive twice, so a vehicle remembers
the numbers of those it has done. A command counts as done when the vehicle has answered with its number, not before.

A command that has expired is dropped, and the log says so. One with an action that is not known, or one that cannot be read, is
never sent: the function fails after the others are sent, so that the queue keeps the message, or moves it to its queue for
failed ones after a few tries.
"""
import json

import fleet

iot = fleet.client("iot-data")

LONGEST_EXPIRY = 604_800  # seconds, the most that IoT Core takes for a message


def handler(event, context):
    sent, expired, refused = 0, 0, []
    for record in event["Records"]:
        try:
            command = fleet.check_command(json.loads(record["body"]))
        except (ValueError, RecursionError):
            refused.append(record["messageId"])
            fleet.log("command refused", message_id=record["messageId"], reason="it is not JSON")
            continue
        except fleet.Unreadable as reason:
            refused.append(record["messageId"])
            fleet.log("command refused", message_id=record["messageId"], reason=str(reason))
            continue
        left_ms = command["expires_at"] - fleet.now_ms()
        if left_ms <= 0:
            expired += 1
            fleet.log("command dropped, it has expired", command=command["id"], late_seconds=-left_ms // 1000)
            continue
        send(command, left_ms)
        sent += 1
    fleet.log("batch done", records=len(event["Records"]), sent=sent, expired=expired, refused=len(refused))
    if refused:
        raise RuntimeError(f"{len(refused)} of {len(event['Records'])} messages are no command to send: " + ", ".join(refused))


def send(command, left_ms):
    # Only the known fields go to the vehicle. messageExpiry is in seconds: IoT Core drops the command itself when the vehicle
    # is still without a signal by then.
    message = {name: command[name] for name in ("kind", "id", "vehicle", "action", "issued_at", "expires_at")}
    iot.publish(topic=f"fleet/{command['vehicle']}/commands", qos=1, payload=json.dumps(message).encode(),
                contentType="application/json", messageExpiry=min(max(1, left_ms // 1000), LONGEST_EXPIRY))
    fleet.log("command sent", command=command["id"])
