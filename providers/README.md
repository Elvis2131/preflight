# Provider data

Everything Preflight knows about a cloud is data in this folder, not code.

| Where | What it says |
|---|---|
| `<cloud>/*.yaml` | How a Terraform resource maps onto the model: its type, its attributes, how it fails |
| `<cloud>/services/*.yaml` | What a service can connect to, with a citation for every fact |

This page is about the second kind. It is for the person writing a service record. The decisions behind it are
[ADR-009](../docs/adr/ADR-009-connection-policy-and-evidence.md) (what counts as evidence) and
[ADR-010](../docs/adr/ADR-010-service-catalogue.md) (the catalogue).

## The one rule

Write down only what you read on an official page today, in that page's words. If you cannot find it, leave it out.
A gap gives "could not check", which is honest. A guess gives a wrong answer that looks proven.

## How your facts become answers

A design draws an arrow from one service to another. The arrow shows where **data flows**. `core.CheckConnection`
reads both services' records and gives one answer:

| Answer | What has to be in the data |
|---|---|
| possible | A `connections` entry that fits; or the sender runs customer code and the receiver `accepts` something |
| not supported (red) | A `not_supported` entry about what the arrow is for; or a `closed_lists` entry with `stated_by`, when the design states that purpose, the sender runs no customer code and the other end has been surveyed too |
| no documented way (amber) | Nothing fits, **and** the sender has an `outbound_survey`, **and** the receiver has an `inbound_survey` |
| could not check | Anything else |

So a half-written record is safe. It can only say "possible" about what you cited, and "could not check" about the
rest. Red and amber take deliberate extra work, because telling somebody that a real design is wrong is the worst
mistake this data can make.

## Adding a service, step by step

1. Check the service is in `services/_directory.yaml`. Add it if not. That alone gives it an identity and nothing more.
2. Create `services/<service>.yaml`. Read the service's own guide: security, networking, logging, monitoring, events,
   backup, and its "integrations" or "working with other services" pages.
3. Write `runs_customer_code`, `settings`, `accepts` and `connections`. This is already useful. You can stop here.
4. Add `not_supported` and `closed_lists` only where a page says so in words.
5. Add the surveys last, once you have read every page listed under "Surveys" below.
6. Run the checks:

```sh
go test ./core ./providers/...          # the loader, and sweeps over every pair of services
go run ./cmd/check-service-quotes sqs.yaml   # fetches the pages this file cites and looks for every quote
go run ./cmd/check-service-quotes            # the same for every file, which is slow
```

Before writing a record, write down in `<cloud>/testdata/pairs/<you>.yaml` which connections AWS documents for the service, each
with its page, and which answers would be wrong. `TestCheckConnection_PairFiles` keeps them true. Write a row from the page,
never from what the evaluator said.

The loader reports every problem at once, with the file and the entry. It refuses unknown and misspelled keys.

## What counts as evidence

Every fact has `sources`. Each one has:

- `url`: a page on the cloud's own documentation site, over https, without a query string. Blogs, forums, re:Post,
  Terraform documentation and other people's diagrams do not count.
- `quote`: at least five words copied from that page as one unbroken run. No `...`, no tidying up. Paste it as it reads,
  including odd spacing around links and code.
- `checked`: the day **you** read it there, as `YYYY-MM-DD`. Do not copy the date from another entry.

A quote has to prove the fact, not just mention the topic:

- It names the other end. If it cannot (a heading above a bullet list, for example), say why it still covers it in
  `covers_ends_because`.
- "Service A **integrates with** service B" is not enough. Find the sentence that says what is sent, and which way.
- "such as", "for example", "includes" and the like mean the page has not listed everything. The loader then asks for
  `maybe_also`: what else could it be?
- `maybe_also` is also for ends that fit the words but may not really work. "Any web address" includes a static
  website, which cannot answer the call. Put your own code in `to` and the addresses in `maybe_also`.
- A page that does not mention something is **not** a no. A refusal needs a sentence with a refusal in it.

## Worked example

An invented cloud, so nothing here is a claim about a real one. This example is loaded by a test
(`TestReadmeExample`), which also fails if a field of the format is missing from it.

### `_directory.yaml`: every service a design can name

```yaml
# _directory.yaml
provider: example
docs_host: docs.example.test            # the only site citations may come from
identities:
  - id: example_database                # the id designs use: a Terraform resource type or a palette id
    name: Example Database              # shown to users
  - id: example_database_serverless
    name: Example Database Serverless
  - id: example_function
    name: Example Function
  - id: example_store
    name: Example Store
    also_called: [object storage]       # other names the pages use, so the loader can see that a quote names it
  - id: example_metrics
    name: Example Metrics
  - id: example_directory
    name: Example Directory
  - id: example_server
    name: Example Server
  - id: example_cluster
    name: Example Cluster
  - id: example_firewall
    name: Example Firewall
  - id: example_subnet
    name: Example Subnet
    role: network_part                  # network_part or identity: judged by the routing and permission checks instead
```

### `_groups.yaml`: services that several facts share

```yaml
# _groups.yaml
groups:
  - name: servers
    meaning: Things that run a database client the customer installs.
    members: [example_cluster, example_server]
```

A group is only shorthand. The loader replaces it with its members, so one wrong member is a wrong fact in every
entry that uses it. Make a group when a page treats the members alike, not because they feel similar.

### A full record

```yaml
# example_database.yaml
id: example_database

# Other identities that behave the same. states says which settings the identity itself settles.
also:
  - id: example_database_serverless
    states: {deployment: serverless}
    sources:
      - {url: https://docs.example.test/database/serverless, quote: Serverless is a deployment option of Example Database., checked: 2026-01-15}

# Can the customer run their own program inside it? If yes, it can call anything that accepts calls, and it never
# needs an outbound survey. Triggers and SQL extensions are not this: write those as connections.
runs_customer_code:
  answer: false
  # conditions: []                      # required when the answer is true
  sources:
    - {url: https://docs.example.test/database/overview, quote: Example Database is a fully managed database service., checked: 2026-01-15}

# Design choices that change an answer below. Leave settings out if there are none.
settings:
  - key: deployment                     # one of the keys a design can state; see "Settings"
    label: deployment option            # shown to users: "the deployment option of Example Database"
    terraform_attribute: deployment_mode    # leave out if the resource type is the choice and also has the other one
    values:
      - {value: node_based, label: node-based, also: [provisioned]}   # also: other spellings designs use
      - {value: serverless, label: serverless}
    sources:
      - {url: https://docs.example.test/database/serverless, quote: You choose the deployment option when you create the database., checked: 2026-01-15}

# What it takes from any caller that is allowed in. This is what makes "a function calls it" possible.
accepts:
  - traffic: tcp                        # http, https, tcp, udp, data_api or management_api
    when: any                           # required once the service has settings
    conditions:                         # what has to be set up; [] if nothing
      - The security group must let the caller in.
    default_port:                       # optional; offered as a suggestion, never assumed silently
      number: 5000
      sources:
        - {url: https://docs.example.test/database/connect, quote: The default port for the database is 5000., checked: 2026-01-15}
    except: [no_example_functions]      # refusals below that this general rule must not cover up
    sources:
      - {url: https://docs.example.test/database/connect, quote: Clients connect to the endpoint of the database over TCP., checked: 2026-01-15}
  - traffic: management_api             # creating, changing and deleting it; not application traffic
    when: any
    conditions: []
    sources:
      - {url: https://docs.example.test/database/api, quote: Use the API to create and delete databases., checked: 2026-01-15}

connections:
  # The other service does the work: it reads from the database. Data still flows out, so it is still "to".
  - mechanism: change_stream            # a short, stable name for this one feature
    summary: Example Metrics reads the database's change stream.   # shown to users
    to: [example_metrics]
    purpose: [event]                    # request, event, log_or_export, replication, administration
    when: {deployment: [node_based]}
    opened_by: target                   # who opens the network connection: source, target or service_side
    sent_by: service                    # customer_code: something you wrote makes the call. service: the cloud does
    conditions:
      - Turn on the change stream.
    sources:
      - {url: https://docs.example.test/database/streams, quote: Example Metrics polls the change stream for new records., checked: 2026-01-15}

  # Data flows in, so the other end is "from".
  - mechanism: bulk_load
    summary: The database loads files from a bucket.
    from: [example_store]
    purpose: [log_or_export]
    when: any
    opened_by: service_side             # the cloud moves it on its own network; your network rules play no part
    sent_by: service
    conditions: []
    sources:
      - {url: https://docs.example.test/database/load, quote: You can load data into a table from object storage., checked: 2026-01-15}

  # The page leaves the list open, so this names what it says and admits the rest.
  - mechanism: sql_web_call
    summary: SQL in the database calls a web address.
    to: ["accepts:https"]               # any service that accepts this traffic
    maybe_also: ["accepts:http"]        # never "possible", but never warned about either
    covers_ends_because: The sentence is about any HTTPS address, whichever service answers there.
    except: [no_web_calls_to_store]     # refusals below that this general rule must not cover up
    purpose: [request]
    when: {deployment: [serverless]}
    opened_by: source
    sent_by: customer_code
    conditions: []
    sources:
      - {url: https://docs.example.test/database/sql, quote: The function can call web services such as HTTPS endpoints., checked: 2026-01-15}

  - mechanism: client_tools
    summary: A database client on the server copies tables into the database.
    from: ["group:servers"]
    covers_ends_because: The page is about any machine the client is installed on.
    purpose: [replication]
    when: any
    opened_by: source
    sent_by: customer_code
    conditions: []
    sources:
      - {url: https://docs.example.test/database/copy, quote: Install the client on a machine and run the copy command., checked: 2026-01-15}

  - mechanism: read_copy
    summary: A read copy follows the database.
    to:
      # This when is about the OTHER service's settings. same is asked for when both services have the same setting:
      # name it if the two values have to match, or write same: none.
      - {service: example_database, when: any, same: deployment}
    purpose: [replication]
    when: {deployment: [node_based]}
    opened_by: service_side
    sent_by: service
    conditions:
      - The copy must have the same deployment option.
    sources:
      - {url: https://docs.example.test/database/copies, quote: Example Database keeps the read copy up to date., checked: 2026-01-15}

  - mechanism: directory_sign_in
    summary: The database checks passwords with Example Directory.
    to: [example_directory]
    signs_in: true                      # an "authenticates via" arrow can mean this one
    purpose: [request]
    when: any
    opened_by: service_side
    sent_by: service
    conditions: []
    sources:
      - {url: https://docs.example.test/database/sign-in, quote: The database checks each password with Example Directory., checked: 2026-01-15}

# The page says no, in words, about these two services. One missing feature is not a refusal if another way exists.
not_supported:
  - mechanism: no_example_functions
    statement: Example Function cannot connect to Example Database.   # shown to users
    from: [example_function]
    purpose: [request, event, log_or_export]
    when: any
    fix: Run the code on a server instead.                            # shown to users
    sources:
      - {url: https://docs.example.test/database/limits, quote: Connections from Example Function are not supported., checked: 2026-01-15}

  - mechanism: no_web_calls_to_store
    statement: SQL in Example Database cannot call Example Store.
    to: [example_store]
    purpose: [request]
    # This refuses requests only. An arrow that does not say what it is for could mean something else, so it is not
    # refused, unless you can write down why it cannot.
    covers_unstated_because: Web calls are the only way a serverless database sends anything.
    when: {deployment: [serverless]}
    fix: Copy the data with a program on a server.
    sources:
      - {url: https://docs.example.test/database/sql, quote: Web calls to Example Store are not supported., checked: 2026-01-15}

# The page lists every other end a feature above can have, and says so.
closed_lists:
  - mechanisms: [change_stream]         # the connections it limits; both must name the same services
    summary: The change stream has a fixed set of readers.            # shown to users
    limits: [to]                        # to, from or both
    when: any
    count: 2                            # count the items on the page, then write them all
    items:
      - {text: Example Metrics dashboards, services: [example_metrics]}
      - {text: the desktop viewer, no_identity: true}                 # on the page, but not something a design can draw
    # Only with stated_by can the list refuse anything: a design that says "event" can only mean this mechanism.
    stated_by:
      purpose: [event]
      because: The change stream is the only way events leave the database.
    fix: Read the change stream with your own code and pass it on.
    sources:
      - {url: https://docs.example.test/database/streams, quote: The change stream can be read by the following., checked: 2026-01-15}

# "I looked everywhere, and this is all of it." Needed before anybody is warned.
outbound_survey:
  checked: 2026-01-15
  when: {deployment: [node_based]}      # the settings you looked at
  fix: Put a function or application between them that reads the database.   # optional; there is a default
  covers:                               # all six are required; replication is optional
    requests:
      found: [directory_sign_in, sql_web_call]   # every connection with "to" must be found somewhere
      sources:
        - {url: https://docs.example.test/database/sql, quote: This page lists the functions that make requests., checked: 2026-01-15}
    logs:
      found: []                         # nothing there: cite the page that would have said so
      sources:
        - {url: https://docs.example.test/database/logs, quote: Logs stay in the database and expire., checked: 2026-01-15}
    events:
      found: [change_stream]
      sources:
        - {url: https://docs.example.test/database/streams, quote: Database events are written to the change stream., checked: 2026-01-15}
    notifications:
      found: []
      sources:
        - {url: https://docs.example.test/database/alerts, quote: Alerts are shown in the console only., checked: 2026-01-15}
    backup_export:
      found: []
      sources:
        - {url: https://docs.example.test/database/backup, quote: Backups stay inside the database service., checked: 2026-01-15}
    ml:
      found: []
      sources:
        - {url: https://docs.example.test/database/features, quote: This table lists every feature by version., checked: 2026-01-15}
    replication:
      found: [read_copy]
      sources:
        - {url: https://docs.example.test/database/copies, quote: Example Database keeps the read copy up to date., checked: 2026-01-15}
  exceptions:                           # settings you did not or could not survey; every value goes somewhere
    - when: {deployment: [serverless]}
      because: SQL in a serverless database can call any web address.   # shown to users
      when_unstated: warn               # warn: "no documented way, unless it is serverless". Or not_assessable
      sources:
        - {url: https://docs.example.test/database/sql, quote: The function can call web services such as HTTPS endpoints., checked: 2026-01-15}

# The same, for what it brings in by itself.
inbound_survey:
  checked: 2026-01-15
  when: any
  found: [bulk_load, client_tools]      # every connection with "from"
  sources:
    - {url: https://docs.example.test/database/load, quote: These are the ways to load data into the database., checked: 2026-01-15}
```

### A service that only has an API for administering it

```yaml
# example_firewall.yaml
id: example_firewall
runs_customer_code:
  answer: false
  sources:
    - {url: https://docs.example.test/firewall/overview, quote: The firewall inspects requests for your resources., checked: 2026-01-15}
administration_only: true               # required when accepts has no application traffic, so it is never an oversight
accepts:
  - traffic: management_api
    conditions: []
    sources:
      - {url: https://docs.example.test/firewall/api, quote: Use the API to create and change rules., checked: 2026-01-15}
```

## Choosing the right words

**Which file does a connection go in?** The file of the service that does the work, and only there. Lambda polls SQS,
so that is in `lambda.yaml` as `from: [aws_sqs_queue]`, not in `sqs.yaml`. The same mechanism written in two files is
refused.

**`to` or `from`?** Follow the data, not the call. A service that fetches rows from yours receives data, so in your
file it is `to`, opened by the target.

**The service that does the work has no file yet?** Write its file, even if that one connection is all it says. A
record without surveys never warns or refuses anything by leaving something out.

**`opened_by`.** `source` is the end the data leaves, `target` the end it arrives at. Use `service_side` only when the
cloud moves the data on its own network and the design's subnets, routes and security groups play no part. If the page
tells you to open a security group, it is not `service_side`.

**`sent_by`.** `customer_code` if somebody has to write something that makes the call: a function, SQL, a script.
`service` if it happens once a setting is on.

**`purpose`.** Give every purpose a user could reasonably choose for this feature. Work about the service itself
(logs, metrics, audit, exports, backups) is `log_or_export`. Somebody calling and waiting is `request`. Something
announced when it happens is `event`. A second copy kept up to date is `replication`. Changing or operating the other
service is `administration`.

**A service id, `group:`, `accepts:` or `runs:customer_code`?** A service id when the page names it: a fact that names
the other end beats a general one for the same purpose. `group:NAME` when the page treats the members alike.
`accepts:https` (or http, tcp, udp, data_api) when the page says any address of that kind works. `runs:customer_code`
when the page says your own code does it, wherever the code runs. That one is only for `to`, meaning data the code
fetches, such as reading messages. Code calling *into* a service is already covered by `accepts`.

**Settings.** The keys a design can state are `deployment` (`node_based`, `serverless`), `engine`,
`load_balancer_type` and `vpc_attached` (`"true"`, `"false"`, with the quotes). Once a service has settings, every
fact about it, in every file, must say `when`. If you add settings to a service that other files already name, those
files stop loading until each one says which settings it is about. That is on purpose. A value nobody listed gives
"could not check".
A design states a setting through the service's own mapping file: `service_settings` in `<cloud>/<resource>.yaml`,
with the same key and the same Terraform attribute. A test fails if your record needs a setting the mapping never
reads. A setting a design declares but Preflight cannot read (a variable, for example) counts as left open.

**`same`.** When a connection joins two services that have the same setting (often a service and itself), say whether
the values must match: `same: engine` for a copy that needs the same engine at both ends, `same: none` for a query
across two databases. If they must match, a condition has to say so in words.

**One feature or all of them?** A `not_supported` entry refuses its `purpose` and nothing else. "A cannot send events
to B" does not refuse an arrow that may stand for a log export. It also may not contradict a connection recorded
between the same two services: the loader compares them.

**`when_unstated`.** What to say when the design leaves the setting open. `warn` keeps the amber answer and names the
exception; use it when the excepted choices are the unusual ones. `not_assessable` asks the user to choose first.

## Closed lists

A list is closed only when the page says it is complete: "the following are supported", "one of these destinations",
or a table that is the definition of the feature. "Works with services such as", an integrations page, or a list of
examples is not closed.

Leave `stated_by` out unless a design that states the purpose cannot mean anything else. The loader refuses it if
another connection in the same file has that purpose and reaches something that is not on the list. Without `stated_by`
the list refuses nothing. Either way `check-service-quotes` compares it with the page. If it says `LIST CHANGED`,
remove `stated_by` until somebody has read the page again.

Each source's quote must be the words directly above the list or table on the page. If the page splits the list over
several tables, cite the words above each one, in order, and write all the items as one list. A feature that works in
more than one way (a push to a web address, a delivery inside the cloud) is several connections: name them all in
`mechanisms`.

If "any web address" is on the list, write `accepts:https`. Such a list refuses only services that take no
application traffic at all, because any other might answer at a web address.

## Surveys

An outbound survey says "I looked for every way this service sends data". Read at least: the feature list, the
"working with other services" pages, logging, monitoring, events, notifications, backup, export, machine learning,
and, for a database, every engine's extensions. Then:

- List under `found` every connection you recorded. The loader refuses a survey that misses one.
- For a kind with nothing in it, cite the page that would have listed it.
- If a page is open-ended for some setting, make that an exception. Do not survey what you did not read.
- Include what is easy to forget because nobody thinks of it as traffic: encryption keys, certificates, stored
  credentials, and the directory it checks passwords with. People draw those arrows too.
- Include what AWS joins with settings alone: an EventBridge pipe or rule, or a CloudWatch alarm. If the page shows it
  between these two services, it is possible, and the condition says what to create. If it takes code of your own in
  between, it is not.
- Read the pages of every engine and edition the service has. What one engine can do is not listed under another.
- If the service can call any address (webhooks, HTTP targets, custom scripts), do **not** write a survey. Nothing can
  be ruled out.

An inbound survey is about data the service brings in to do its job, not files an administrator points it at while
setting it up. Without one, nobody is ever warned about an arrow into this service.

## What the checks cannot catch

Ask somebody else to read your record against the pages, looking for these:

- a quote that is on the page but is about a different feature, edition or direction
- a condition that was left out ("only in the same Region", "standard queues only")
- a survey that skipped a page, or a feature that only one engine has: this is what puts a false warning on a real
  design
- a list treated as closed that only looks complete
- a refusal that is true for one feature while another feature does the job
- a group with a member the page does not mean

Being listed is not being reviewed, and being reviewed is not being simulated: a record here says two services can be
connected. It does not say Preflight can predict what happens when one of them fails.
