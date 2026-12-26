# Second blind set, 2026-12-25

`connections.json` is 88 connections and `networks.json` is 18 small private networks. Each has the answer AWS
documentation gives, the page and its words. Both were written from pages fetched that day by a reviewer who built none
of Preflight, before opening any service record, pair file, test or the first key. Neither file is ever edited. A row
that turns out to be wrong goes in `secondKeyWasWrong` in `blind2_test.go`, with the page that proves it.

## Raw score

Every row was sent once to a running server built from commit a583c3d, before anybody had seen a difference. **This is
the score to quote.** It does not change when the data is fixed.

| Connections | Rows | Right | Could not check | Wrong |
|---|---|---|---|---|
| AWS documents it (`possible`) | 63 | 56 | 6 | 1 |
| The author found no way (`no_way_found`) | 23 | 4 | 12 | 7 |
| AWS says no (`not_supported`) | 2 | 2 | 0 | 0 |
| **All** | **88** | **62** | **18** | **8** |

No warning and no refusal was wrong: all 4 ambers and both reds agree with the key.

The eight differences:

- Q68, Q69, Q73, Q80, Q82 and Q88: Preflight said possible, the key found no way. **The key is wrong in all six.**
  The author had read only the page about direct targets. AWS documents each one on another page.
- Q44: flow logs of a VPC to Firehose. AWS documents it. Preflight said that a VPC is not traffic.
- Q77: flow logs to a function. AWS lists three places and a function is none of them. Same answer as Q44.

| Networks | Rows | Right | Wrong |
|---|---|---|---|
| | 18 | 17 | 1 |

N04 was wrong: a gateway endpoint in a VPC that does not state DNS hostnames read "works". N05 and N15 are counted as
right although they said less than they could: "could not be checked", and "blocked" for the call itself.

## How it was made

- The rows were written down and hashed first (SHA-256 of the list of connections f9dc2c3d..., of the networks
  b578a1c5...). Only then was the server started.
- 35 of the 88 pairs are also in the first key, by chance. On the 53 others the score is 38 right, 9 could not check and
  6 wrong, of which 4 are mistakes of the key.
- The drawings in `networks.json` were made from the sentence in `design` after the sentence was fixed.

## Limits

- One person wrote it, from documentation alone. Nothing was tried in an AWS account.
- The reviewer had read a list of earlier mistakes (18 pairs) and left those pairs out.
- The rows were chosen, not drawn at random, so the totals do not say how often a user would see a wrong answer.
