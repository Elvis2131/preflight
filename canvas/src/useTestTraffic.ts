import { useEffect, useRef, useState } from "react";
import { getTestOffers, runLiveJourneys, type LiveJourney } from "./api";
import { isNews, testOfAnswer } from "./liveFeed";
import type { LiveTraffic } from "./liveStore";
import type { TestOffer, TestSend } from "./liveTraffic";
import { changed, sendOf, stillFit, type Drafts } from "./testSend";

const SETTLE_MS = 800; // after a path was edited

// useTestTraffic holds what a test of the local environment sends and what the server said about it. The bar on the drawing and
// the panel beside it use the same one.
//
// environment stands for the one that runs now, or is null while there is none or one is being built. paths stands for the
// described paths. version gives the version of the design on screen, and makes one when there is none.
export function useTestTraffic({ sessionID, live, environment, paths, designKey, version, inWords }: {
  sessionID: string; live: LiveTraffic; environment: string | null; paths: string; designKey: string; version: () => Promise<number>; inWords: (message: string) => string;
}) {
  const [offers, setOffers] = useState<TestOffer[] | null>(null);
  const [drafts, setDrafts] = useState<Drafts>({});
  const [chosen, setChosen] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [before, setBefore] = useState<string>(); // the test there was when this one was sent
  const [error, setError] = useState<string | null>(null);
  const [report, setReport] = useState<{ designKey: string; journeys: LiveJourney[] } | null>(null);
  const [again, setAgain] = useState(0);
  const latest = useRef({ version, inWords, offers });
  const round = useRef(0); // a design that is replaced drops the answers that are on their way
  useEffect(() => { latest.current = { version, inWords, offers }; });
  const choose = (id: string | null) => { setChosen(id); live.about(id ?? undefined); };
  const said = (e: unknown) => latest.current.inWords(e instanceof Error ? e.message : String(e));

  const offered = useRef("");
  useEffect(() => {
    if (environment === null) return;
    let closed = false;
    const first = offered.current !== environment;
    offered.current = environment;
    const timer = setTimeout(async () => {
      const mine = round.current;
      try {
        const found = await getTestOffers(sessionID, await latest.current.version());
        if (closed || mine !== round.current) return;
        const before = latest.current.offers ?? [];
        setDrafts((was) => stillFit(was, before, found));
        setOffers(found);
        setError(null);
      } catch (e) { if (!closed && mine === round.current) setError(said(e)); }
    }, first ? 0 : SETTLE_MS);
    return () => { closed = true; clearTimeout(timer); };
  }, [sessionID, environment, paths, again]);

  // That a test could not be sent is said until something newer is known. That the offers did not come is said until they do.
  const loaded = offers !== null;
  useEffect(() => {
    if (!error || !loaded) return;
    const then = live.now().state;
    return live.subscribe(() => { if (isNews(then, live.now())) setError(null); });
  }, [error, loaded, live]);

  const send = async (ids: string[]) => {
    if (ids.length === 0) return;
    choose(ids[ids.length - 1]); // the bar goes on with the last of them
    const mine = round.current, last = live.now().state.test?.id;
    setBefore(last);
    setBusy(true);
    setError(null);
    try {
      const { journeys } = await runLiveJourneys(sessionID, await latest.current.version(), ids.map((id) => ({ id, request: sendOf(id, offers ?? [], drafts) })));
      if (mine !== round.current) return;
      setReport({ designKey, journeys });
      // The feed carries the test while it runs. When it did not, the answer has the end of it.
      const test = journeys.length > 0 && testOfAnswer(journeys[journeys.length - 1]);
      if (test && live.now().state.test?.id === last) live.receiveTest(test);
    } catch (e) {
      if (mine === round.current) setError(said(e));
    } finally {
      if (mine === round.current) setBusy(false);
    }
  };

  return {
    offers: offers ?? [], loaded, drafts, chosen, choose, busy, before, error, report, send,
    edit: (ids: string[], change: Partial<TestSend>) => setDrafts((was) => changed(ids, change, offers ?? [], was)),
    look: () => setAgain((n) => n + 1),
    // The environment can stay, and the paths can be the same: the offers for the new design are asked for all the same.
    drop: () => { round.current += 1; setOffers(null); setDrafts({}); choose(null); setBusy(false); setError(null); setReport(null); setAgain((n) => n + 1); },
  };
}

export type TestTraffic = ReturnType<typeof useTestTraffic>;
