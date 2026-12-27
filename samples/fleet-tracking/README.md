# Fleet tracking

Sample code for the design **Fleet tracking platform** (`golden/templates/fleet-tracking`): the code behind five of its boxes,
and vehicles that drive around a city so that something happens. Positions come in over MQTT, go through a stream, and end up
on a live map. Trips, harsh braking and speeding are found on the way, people are told about them, and a command goes back to
a vehicle and is answered.

It is small on purpose. Python 3.14, no framework, and `boto3` as the only library; the vehicles also use `paho-mqtt`.

## Try it

Open **Without Docker** in the [quick start](../../README.md#quick-start) and run Preflight that way, with what the table there
lists for the local environment. The Docker image of Preflight has no sample code, so the button of step 2 is missing there. You
still need Docker itself, because the parts and the vehicles run in containers.

To see the three functions work, start the Floci in [samples/floci](../floci/README.md) first and choose it under **Settings**.

1. In Preflight, start from the template **Fleet tracking platform**.
2. Press **Use the sample code**. That links the folders here to their boxes, as [preflight.json](preflight.json) says.
3. Press **Build locally** and wait until it is ready. Open the link of **Fleet services**: that is the live map, still empty.
4. In a terminal, in the folder of the repository:

```bash
samples/fleet-tracking/fleet drive   # six vehicles start driving
samples/fleet-tracking/fleet check   # sends one more vehicle through everything and says what works
samples/fleet-tracking/fleet stop    # parks the vehicles and stops them
```

After you build again, run `fleet drive` again.

On the map, choose a vehicle and send it a command. Within a minute or two one of them brakes hard, drives too fast or
disappears in a tunnel.

`fleet` finds what Preflight started by itself. With a Floci or a fleet API somewhere else, name them: `--aws`, `--region` and
`--api`. `fleet --help` lists the options. It was tried on macOS. It has a way for Linux as well, which was not tried.

## Send a test and see it on the drawing

When the environment is ready, choose one of the paths of the design and test it. What to send is filled in: the tests are in
[preflight.json](preflight.json). The drawing shows where the test is, and names the part that is the cause when it stops. The tests use
a vehicle of their own, `TEST-1`.

| Path | What is sent | What it does |
|---|---|---|
| A vehicle reports where it is | One position, to the topic of the vehicle | The position writer stores it in the table |
| Harsh driving is found in the stream | Three positions: 50 km/h, 12 km/h, parked | Trips finds the braking and tells the event bus. The alert handler stores it and tells people |
| A dispatcher opens the live map | `GET /trips` | The fleet services read the trips from the table. They ask again only after two seconds. A second test right away makes no call to the table, and Preflight then says that the answer may have come from memory |
| The live map moves | One position, into the stream | The fleet services read it. They do not use the cache, so the last step cannot be seen |
| A command goes out through the vehicle gateway | `POST /vehicles/TEST-1/commands` | The command goes over the queue to the command sender, which publishes it. **Test the first path before this one**: the fleet services take no command for a vehicle they have never heard of |

Three paths have no test of their own, and are offered a plain message or request:

- **A vehicle leaves its area and people are told.** The local AWS has no Location Service, and the code here knows no such alert.
- **A dispatcher plans a trip.** Planning is not in this sample, so nothing uses the database.
- **Every position is kept for reports.** Firehose collects positions for up to five minutes before it writes a file, which is longer than a
  test waits. No code of this sample is on that path.

The position writer, the alert handler and the command sender only run in a Floci that can start functions, such as the one in
[samples/floci](../floci/README.md). Without one, a test cannot be followed past the stream or the queue in front of them.

## When something does not work

Start with `fleet check`. It prints one line for each step and ends with 1 when a step failed:

- `ok`: it is as it should be.
- `MISSING`: it is not there yet and the wait is over. Something did not run or did not answer. The line says where to look.
- `WRONG`: it is there and is not what it should be. Something ran and has a mistake.

It leaves a vehicle `CHECK-1` with one short trip and one alert behind each time.

All parts write their log as lines of JSON: `docker logs <container>`. A function in [samples/floci](../floci/README.md) is
different. Floci removes its container when it runs too long or cannot start, and after five quiet minutes. Read its log in the
console: open http://localhost:4500, choose **CloudWatch Logs** and the group of the function, such as
`/aws/lambda/preflight-alert-handler`, and press **Run query**.

Whether the three functions are started by their queue or stream depends on your Floci: it can only run functions when it may
start containers. The one that Preflight starts may not. [samples/floci](../floci/README.md) sets up one that can, and Preflight
says after the build whether it did. If not, their code runs as a container that nobody calls. The map and the trips then still
work, and `fleet check` reports the stored position, the alerts and the commands as `MISSING`.

## The parts

| Folder | Box | What it does |
|---|---|---|
| `position-writer` | Position writer (Lambda), started by the telemetry stream | Stores the last position of each vehicle, only when it is newer than the stored one. What it cannot read goes to the queue for failed telemetry, with the reason and its place in the stream. |
| `alert-handler` | Alert handler (Lambda), started by the alerts queue | Stores each harsh braking and speeding once, by the id of the event, and publishes it to the topic for people. |
| `command-sender` | Command sender (Lambda), started by the commands queue | Publishes a command to the topic of its vehicle. Drops the expired ones and never sends an action it does not know. |
| `trips` | Trips and driving analysis (Flink) | Reads the stream and finds trips, harsh braking and speeding. **This is not Flink**, see below. |
| `fleet-services` | Fleet services (EKS) | The fleet API and the live map on port 8080. `app.py` lists the addresses. |
| `vehicles` | not a box | The vehicles (`drive.py`) and the check (`check.py`). |
| `shared` | copied into every image | The messages, the clients for AWS, the log and the reader of the stream. The messages are described at the top of `fleet.py`. |

Every queue and stream here can deliver the same thing twice, and late. The code expects that: writes have conditions, an alert
is marked when it was sent, a vehicle remembers which commands it has done, and `trips` notes how many events of a trip it has
told. Only when a part is cut off at the wrong instant can something still come twice: a message to people, an event of a trip, or
a note about a message that cannot be read. Losing one would be worse.

After a restart `trips` reads the stream again from the beginning and finds the same trips. The fleet services read the last ten
minutes again and take the rest from the table. Commands from before that are no longer shown.

## What is different from AWS

- **Trips is a plain container, not Flink.** The logic is the same as a Flink job would have (`driving.py`). Flink would add a
  state that is saved, so that a restart does not read everything again; several machines, when one cannot keep up; and waiting
  a while for positions that arrive late. Here a late position is left out of the trip.
- **Floci 2.2.0 does not bring commands to the vehicles.** A message that is published through the API of IoT Core reaches the
  rules, but not the vehicles that listen over MQTT. So the vehicles' program reads the commands from the stream and hands them
  over itself (`vehicles/floci.py`), also after a vehicle had no signal, as IoT Core does. The command sender is the one for AWS
  and knows nothing of this.
- **The vehicles use MQTT over WebSocket on Floci's own port, without a certificate.** On AWS they need one.
- **The rules of IoT Core and of the event bus pass everything on.** The drawing does not say what they select. So commands and
  answers come through the stream as well, the queue for failed telemetry gets a copy of every message, and the alert handler sees
  events that are no alert. The code leaves alone what is not for it.
- **A message goes to the queue for failed ones after three tries.** The drawing does not say how many, so Preflight takes three in
  the local environment. In the export as code you choose the number.
- **The database, the live map cache, Location and the staff sign-in are not used.** The database of the local copy is no real
  one, and no load balancer stands in front of the page. So anybody who can open the page can send a command. Its port is open to
  your own computer only.
- **The fleet services put nothing on the event bus.** The drawing has an arrow for job events; planning jobs is not in this sample.

## `ReportBatchItemFailures`

The code works without this setting of the triggers. A function then fails for its whole batch, and all of it is tried again:

- The position writer fails only when AWS does not answer. The next try skips the positions that were stored. For that long, the
  rest of the shard waits.
- The alert handler and the command sender fail when a message cannot be read, after they have dealt with the others. The others
  come again with it, and after three tries they can end up in the queue for failed ones too, although nothing is wrong with them.
  Alerts are not sent again. **Commands are sent again**, until they expire; the vehicles do each one once.

With `ReportBatchItemFailures` a function can name the messages that failed, and only those come again. If you switch it on, also
change the three functions: instead of raising an error they return
`{"batchItemFailures": [{"itemIdentifier": "<messageId>"}]}`. For the stream it is the sequence number of the first record that
failed, and Lambda tries again from there. Do not switch it on alone, and do not return this without the setting: AWS says
partial responses "are not processed by Lambda unless the `ReportBatchItemFailures` feature is explicitly turned on for your event
source mapping"
([AWS](https://docs.aws.amazon.com/lambda/latest/dg/services-kinesis-batchfailurereporting.html), 2026-12-27).

## Before you use this for real

- **Sign-in.** Put Cognito on the load balancer and check the signed header it adds in the fleet API. Say who may send commands, and
  keep a record of who sent which.
- **Vehicles.** One certificate for each vehicle, a policy that lets it use only its own topics, and its name as the client id, so
  that its session lasts while it has no signal. The function trusts IoT Core that a vehicle speaks for itself.
- **Rules.** Let the rule for the stream select only the topics under `fleet/`, and send only messages that failed to the queue for
  failed telemetry.
- **Tables.** They have one key, `id`, so `/trips`, `/alerts` and the start of `trips` read a whole table. Use the vehicle as the
  partition key and the time as the sort key, and let old items expire.
- **Trips.** Move `driving.py` into a Flink application. One speed limit for all roads (`SPEED_LIMIT_KMH`, 80) is a placeholder too.
- **Fleet services.** Put a real web server in the place of the one from the standard library. With several pods each one reads the
  whole stream, and only the one that took a command shows it before it is sent: keep the live state in the cache that the design has.
- **People.** Where somebody drives, and how, is personal data. Decide how long you keep it and who may see it. The logs here have no
  positions and no names of vehicles, except the log of the made-up ones.
- **Running it.** Choose after how many tries a message goes to a queue for failed ones, and put an alarm on those queues, on errors of
  the functions and on how far the readers of the stream are behind. Name the images by digest and scan them.

## Tests

```bash
python3 -m unittest discover -s samples/fleet-tracking/tests
```

They need no AWS, no `boto3` and no `paho-mqtt`: stand-ins take the place of the clients.
