# ADR-011: Keeping the service records true

- **Status:** Accepted
- **Date decided:** 2026-12-25
- **Ratified into this log:** 2026-12-25
- **Provenance:** the source of candidates and "people approve facts" are the owner's recorded decision D7. How a
  fact is marked, and how the two jobs work, was chosen while building them.

## Context

The service records (ADR-010) are read from AWS and Azure pages that change without telling anybody. Two things go
wrong with time. A page stops saying what a record quotes, and an answer stays green or red on words that are gone. And
AWS adds connections that no record has.

Preflight already has one job that brings in outside data: prices (ADR-006). It fetches a dated snapshot, and one
`POST` on the running server makes that snapshot the active one. Every number in it is then used as it came. That works
because AWS publishes the price itself: a price list is the fact.

Nothing AWS publishes for machines is a fact about connections in that sense. An SDK model shows that a field takes the
ARN of a queue. It does not show who sends what to whom, under which settings, or that anything else is impossible.

## Decision

### 1. What differs from ADR-006

| | Prices (ADR-006) | Connections (this ADR) |
|---|---|---|
| Runs | One shot, `cmd/runnerd`, no login | The same |
| Writes | A snapshot in the price store | Two files in `providers/aws/candidates/` |
| **Becomes active** | A `POST` to the running server | **Never.** A person reads the documentation and writes a cited record, in a pull request |
| Read by an answer | Yes, once active | No |

So there is no endpoint, no switch and no stored state for candidates. The way in is the way for every other record.

### 2. Only one direction is automatic

A machine may propose to know **less**, never more. Losing a quote is something a machine can see. What a page means
is not. Even the automatic direction arrives as a pull request.

**A fact that lost its words is marked, not deleted.** `cmd/check-service-quotes -downgrade` adds one line,
`unconfirmed: <day>`, to the source, the complete list or the list item that has gone from its page. The loader takes
whatever rests on it out of the catalogue and asks every question that this can matter to, before and after. Where the
answer is no longer the same, it writes down that nobody knows, for that pair, those settings and that purpose alone.
Core then answers "could not check" and gives the changed page as the reason. Deleting the entry instead would be
wrong: a deleted connection reads as "no documented way", and a deleted refusal as "possible".

A test marks every cited sentence, list and list item in the real records, one at a time, and asks every question the
mark can touch. No answer may change to anything but "could not check", and one that holds without the lost words has
to stay. "Possible" in a way that nobody had given for that arrow before counts as another answer. A changed list may
name any service now, so no service is warned about, or refused, for what that list is about.

The same goes for how calls reach a provider's own address ([ADR-012](ADR-012-calls-to-provider-addresses.md)): a call
to an address, or from a place, whose words have gone cannot be checked, while the two services still connect.

**Not being able to read a page proves nothing.** A network error, a refusal, a server error, a page cut short, a page
without any words or a redirect to another site changes no record. The job fails, so that somebody sees it. An answer
of "not found" is different: the site was asked, and it no longer has the page. The AWS site also says it by sending the
reader to the top of the guide. If more than ten pages of one site, and more than a tenth of those read there, have
changed at once, the job changes nothing and says so, because then it is the site's layout that changed.

**It never takes a mark back.** When the words return, the job says so and a person removes the line.

Only words count. Links, line breaks, scripts, and the form of quotation marks and dashes do not.

The job runs on Mondays (`.github/workflows/service-quotes.yml`) and opens one pull request. While that one is open it
opens no other and touches no branch, so it cannot overwrite what somebody is writing there.

### 3. Candidates

`runnerd -fetch-candidates` downloads three repositories without signing in. All have the Apache-2.0 licence, and it stops
if one no longer does:

| Repository | What is taken from it |
|---|---|
| `aws/serverless-application-model` | The pairs that a SAM connector can join |
| `aws/api-models-aws` | Services whose API takes the ARN of another service's resource |
| `boto/botocore` | The names of all services |

It leaves out what the records already have, and writes the rest to `providers/aws/candidates/`, with the commit each
repository was read at. Each pair carries today's answer. A pair that the records call undocumented or unsupported is
printed as the one to read first: either the record is wrong, or the source means something else.

It cannot change a reviewed file. It opens two fixed names inside that one folder, through a handle that cannot leave
it, and refuses if the folder is a link. No program embeds the folder, neither P1 nor P2 can import the package, and
the record loader refuses a candidate file that somebody copies over. Tests cover each of these.

There is no schedule for it yet. Run it when somebody has time to read what it finds.

## Rejected alternatives

- **Activate candidates like a price snapshot.** It would turn "a field has this name" into "AWS documents this".
- **Let candidates soften a warning by themselves.** Then an unread file would change answers. The command says it out
  loud instead.
- **Delete a fact whose quote is gone, or drop only a list's `stated_by`.** See section 2. ADR-010 asked a person to
  remove `stated_by`; the mark replaces that, because it also covers what a list says about services not on it.
- **Push the downgrade straight to the main branch.** Reworded pages are common, and a person can often settle one in
  a minute.
- **Restore a fact when its words return.** The words around them may have changed.
- **Read the documentation site for new facts.** The site is not crawled (ADR-010).

## Consequences

- One reworded sentence can turn a green answer into "could not check" until somebody reads the page. That is the
  price of never answering from words that are gone.
- A merged mark can change what a test expects of a design. The pull request shows it, and a person decides.
- GitHub needs one setting for the weekly pull request: Settings > Actions > General > Workflow permissions > "Allow
  GitHub Actions to create and approve pull requests". Checks on that pull request start only after somebody with write
  access approves them, because a workflow's own token opened it.
- Most candidates are not traffic: many are encryption keys. That is why a person reads them.
- Azure has no candidates. Its records get the weekly check like the others.

## Revisit triggers

- Most of the weekly pull requests turn out to be reworded pages, and people start merging or closing them unread.
- AWS or Azure publishes a machine-readable list that states which connections are supported.
- A candidate source leaves the Apache-2.0 licence, or stops being published.
- Somebody wants an answer to depend on a candidate.
