import { describe, expect, it } from "vitest";
import { connectionWords } from "./connectionWords";

describe("the words for the server's answer about a connection", () => {
  it.each([
    ["works", "Works", "ok"],
    ["makes_sense_network_not_checked", "Makes sense. Network not checked", "unknown"],
    ["blocked", "Blocked", "bad"],
    ["no_documented_way", "No documented way", "warn"],
    ["no_documented_path", "No documented way", "warn"],
    ["not_supported", "Not supported", "bad"],
    ["could_not_check", "Couldn't check", "unknown"],
    ["not_assessable", "Couldn't check", "unknown"],
    ["not_traffic", "Not traffic", "neutral"],
    ["possible", "Makes sense", "ok"],
  ])("%s reads %s", (status, text, tone) => {
    expect(connectionWords(status)).toEqual({ text, tone });
  });

  it("never reads a missing or unknown answer as fine", () => {
    for (const status of [undefined, "", "all_good", "satisfied"]) expect(connectionWords(status)).toEqual({ text: "Couldn't check", tone: "unknown" });
  });

  it("keeps an accepted warning a warning, and says who accepted it", () => {
    expect(connectionWords("no_documented_path", "Ada Lovelace")).toEqual({ text: "No documented way (accepted by Ada Lovelace)", tone: "warn" });
    expect(connectionWords("no_documented_way", "Ada Lovelace").tone).toBe("warn");
  });

  it("does not show anything else as accepted", () => {
    expect(connectionWords("not_supported", "Ada Lovelace").text).toBe("Not supported");
    expect(connectionWords("not_assessable", "Ada Lovelace").text).toBe("Couldn't check");
  });
});
