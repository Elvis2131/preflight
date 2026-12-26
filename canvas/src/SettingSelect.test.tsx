import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { SettingSelect } from "./SettingSelect";

const onOff = [{ value: "true", label: "on" }, { value: "false", label: "off" }];
const drawn = (stated: string[]) => renderToStaticMarkup(<SettingSelect label="DNS hostnames" stated={stated} values={onOff} onChange={() => {}} />);

describe("one setting of a service", () => {
  it("shows what the design states, or that it states nothing", () => {
    expect(drawn(["True"])).toContain('<option value="true" selected="">On</option>');
    expect(drawn([])).toContain('<option value="" selected="">Not stated</option>');
    expect(drawn(["maybe"])).toContain('<option value="maybe" selected="">maybe (set in this design)</option>');
  });

  it("says so when the design gives two different answers, and picks neither", () => {
    const html = drawn(["false", "true"]);
    expect(html).toContain("This design says both Off and On. Choose one.");
    expect(html).not.toMatch(/<option value="(true|false|)" selected/);
    expect(drawn(["true"])).not.toContain("both");
  });
});
