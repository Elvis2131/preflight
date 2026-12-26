import { expect, it } from "vitest";
import { answerFor, detailsOf, newProjectForm, projectFormOf } from "./projectForm";

it("what is filled in comes back as it was", () => {
  const form = { ...newProjectForm("eu-west-1"), name: "Shop", description: "Sells tea", owner: "Green", criticality: "tier1", regions: [{ region: "eu-west-1", cidr: "10.0.0.0/12" }, { region: "us-east-1", cidr: "" }] };
  expect(projectFormOf(detailsOf(form))).toEqual(form);
  expect(detailsOf(form)).toMatchObject({ regionsText: "eu-west-1, us-east-1", networkRanges: [{ region: "eu-west-1", cidr: "10.0.0.0/12" }] });
});

it("a range of a region that is on no row stays", () => {
  expect(detailsOf(newProjectForm("eu-west-1"), [{ region: "eu-north-1", cidr: "10.32.0.0/12" }]).networkRanges).toEqual([
    { region: "eu-west-1", cidr: "10.0.0.0/12" }, { region: "eu-north-1", cidr: "10.32.0.0/12" }]);
});

// The server numbers the ranges it was sent, and a row without a range sends none.
it("an answer stands at the row it is about", () => {
  const form = { ...newProjectForm(""), regions: [{ region: "a", cidr: "" }, { region: "b", cidr: "10.0.0.0/33" }, { region: "c", cidr: "10.0.0.0/12" }] };
  const { problems, room } = answerFor(form, {
    fields: [{ field: "name", message: "n" }, { field: "regions.0", message: "r" }, { field: "network_ranges.0", message: "x" }],
    network_ranges: [{ region: "c", cidr: "10.0.0.0/12", says: "Room for 16." }],
  });
  expect([...problems]).toEqual([["name", "n"], ["region 0", "r"], ["range 1", "x"]]);
  expect([...room]).toEqual([[2, "Room for 16."]]);
});
