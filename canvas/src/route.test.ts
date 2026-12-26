import { expect, it } from "vitest";
import { hashOf, routeOf, type Route } from "./route";

it("a place and its address say the same", () => {
  for (const r of [{ page: "projects" }, { page: "new" }, { page: "project", id: "3f2a-1" }, { page: "project", id: "a b/ü%" }] as Route[]) expect(routeOf(hashOf(r))).toEqual(r);
  expect(routeOf("")).toEqual({ page: "projects" });
});

it("a link within the page is no place", () => {
  for (const hash of ["#main-content", "#/project/", "#/project/a/b", "#/elsewhere", "#/project/%E0%A4%A"]) expect(routeOf(hash)).toBeNull();
});
