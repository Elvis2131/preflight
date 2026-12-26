# Blind answer key, 2026-12-25

`2026-12-25.json` is 266 connections, each with the answer AWS documentation gives and the page that says so. It was
written by somebody who had not seen `providers/`, any pair file or any ADR. It is kept exactly as it was handed over
and is never edited. Where a row turned out to be wrong, that goes in a separate list, with the page that proves it.

## Raw score

Every row was asked once, on the data as it stood (commit 026539d), before anybody had seen a difference. **This is the
score to quote.** It does not change when the data is fixed.

| | Random pairs (R) | Real connections (P) | Wrong arrows (N) | All |
|---|---|---|---|---|
| Rows | 100 | 126 | 40 | 266 |
| Right | 48 | 113 | 11 | **172** |
| False warning: AWS documents it, Preflight warned | 7 | 2 | 0 | **9** |
| Missed: AWS offers no way or says no, Preflight said possible | 1 | 0 | 8 | **9** |
| Could not check | 35 | 11 | 21 | **67** |
| The key itself is unsure | 9 | 0 | 0 | **9** |

What stands out:

- Preflight warned 22 times and was wrong 9 of those times. On the random pairs it was wrong 7 times out of 9. None of
  the wrong warnings was red.
- It said "possible" 168 times on rows the key is sure of, and was wrong 9 of those times.
- It could not check a quarter of the rows. 28 of those 67 are connections AWS documents.

False warnings: R001 R004 R006 R019 R051 R067 R086 P090 P096. Missed: R037 N022 N023 N024 N025 N026 N027 N037 N039.
Could not check: R002 R003 R005 R009 R011 R023 R026 R028 R029 R030 R039 R041 R042 R043 R045 R049 R053 R055 R056 R061
R064 R065 R066 R068 R073 R074 R077 R078 R079 R082 R083 R089 R093 R095 R099 P020 P054 P069 P080 P088 P091 P092 P097
P110 P112 P113 N001 N002 N003 N008 N010 N011 N013 N014 N015 N016 N017 N018 N021 N028 N029 N030 N031 N032 N033 N034
N036.

## How it was made

- The author got 100 pairs drawn at random from the 68 services reviewed so far, and then chose 126 real connections and
  40 wrong arrows of their own. Only the random pairs say anything about pairs nobody picked.
- Each row went to `core.CheckConnection` with the purpose and settings the key gives. The key says `application` where
  a design says `request`; that was settled before the first run. `replication` was drawn as a "replicates to" arrow.
- "Right" is possible for possible, and a warning or a refusal for `no_way_found` or `not_supported`. Whether the
  warning was amber or red is not scored.
- With the purpose left out the same data gives 185 right, 5 false warnings, 11 missed and 56 could not check. That was
  worked out in the same run and is only here for comparison.

## Limits

- One person wrote the key, from documentation alone. Nothing was tried in an AWS account.
- `no_way_found` means the author found no way on the pages listed, not that AWS says there is none.
- The 126 and the 40 were chosen, not drawn, so the totals say nothing about how often a user would see a wrong answer.
- Services Preflight has not reviewed are not in it. For those the answer is always "could not check".

## After the fixes: no longer blind

**Do not quote this as a measure of accuracy.** The records were corrected by people who had read the key, one
difference at a time, so a better score here is what the work was for. It says that these mistakes are fixed, not how
many others there are. `TestBlindKey` asks the whole key again on every run, and fails on any false warning or miss.

| | R | P | N | All |
|---|---|---|---|---|
| Right | 67 | 123 | 17 | 207 |
| False warning | 0 | 0 | 0 | 0 |
| Missed | 0 | 0 | 0 | 0 |
| Could not check | 24 | 3 | 23 | 50 |
| The key itself is unsure | 9 | 0 | 0 | 9 |

With the purpose left out it is 194 right, 5 false warnings, 2 missed and 56 could not check. The five warnings are about
events that an EventBridge rule or pipe passes on. They count only when the arrow says "events", and the warning says so. The two
are connections that work for another purpose than the one the key asked about.

No row of the key has been proved wrong. If one is, it goes in `keyWasWrong` in `blind_test.go`, with the page.

Of the nine rows that were missed, five are now refused in AWS's own words (N022, N023, N024, N027, N037) and one is a
warning (N039). Three say "could not check": for N025 and N026 no page we read says in words that it cannot work, and
R037 has a real use, reading a table definition, that counts only when the arrow says "requests".

Eight documented connections are still not checkable:

- R041, R082: AWS says an event bus can call API actions directly. The page does not name CloudFront or WAF.
- R056: any public web address can take the message. The page does not name load balancers.
- R053, R077, P080, P110: the pair is recorded for another purpose, and the hint says which.
- P069: it depends on whether the cache is serverless, which the row does not say.

One judgement to know about. What EventBridge hears of Aurora DSQL, MemoryDB and Keyspaces is the calls that administer
them, through CloudTrail, and a rule could pass those on. An "events" arrow from a data store is read as "when my data
changes", so it still gets a warning (N038, N039). AWS WAF, Global Accelerator and the load balancers hold no data, so there
the same records count.
