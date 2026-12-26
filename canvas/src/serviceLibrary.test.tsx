import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { AvailabilityLine, AvailabilityNote } from "./ServiceAvailabilityNote";
import { awsOnlyCatalog } from "./awsCatalog";
import { labelForService } from "./awsIcons";
import { bestFirst, libraryOrder, matchesSearch } from "./serviceLibrary";
import type { ServedCatalogEntry, ServiceAvailability } from "./api";

const source = { url: "https://docs.aws.amazon.com/general/latest/gr/full_shutdown_services.html", quote: "AWS App Mesh September 30, 2026", checked: "2026-12-25" };
const ended: ServiceAvailability = { ended_on: "2026-09-30", summary: "AWS ended this service on September 30, 2026.", sources: [source] };
const ending: ServiceAvailability = { summary: "AWS ends this service on March 31, 2027.", note: "It takes no new customers.", sources: [source] };
const served = (resource_type: string, extra: Partial<ServedCatalogEntry> = {}): ServedCatalogEntry => ({ resource_type, coverage: "listed", connections_reviewed: false, settings: [], ...extra });

const catalog = awsOnlyCatalog([served("aws_appmesh_mesh", { availability: ended }), served("aws_service:workmail", { availability: ending }),
  served("aws_service:devops-agent", { also_called: ["AWS DevOps Agent"] }), served("aws_lb", { also_called: ["Load Balancer"] })]);

describe("the service library", () => {
  it("lists services by name, and what AWS has ended after them", () => {
    const ids = libraryOrder(catalog).map((s) => s.resource_type);
    expect(ids.at(-1)).toBe("aws_appmesh_mesh");
    expect(ids).toHaveLength(catalog.length);
    const rest = ids.slice(0, -1).map(labelForService); // a service that is still to end keeps its place
    expect(rest).toEqual([...rest].sort((a, b) => a.localeCompare(b)));
  });
  it("finds a service that has ended", () => {
    expect(catalog.filter((s) => matchesSearch(s, "app mesh")).map((s) => s.resource_type)).toEqual(["aws_appmesh_mesh"]);
  });
  it("finds a renamed service under both names", () => {
    expect(labelForService("aws_service:devops-agent")).toBe("AWS Ops Agent");
    for (const query of ["ops agent", "devops agent"]) expect(catalog.filter((s) => matchesSearch(s, query)).map((s) => s.resource_type), query).toEqual(["aws_service:devops-agent"]);
  });
  it("tells the two kinds of Kinesis stream apart", () => {
    expect(catalog.filter((s) => matchesSearch(s, "amazon kinesis")).map((s) => labelForService(s.resource_type)).sort()).toEqual(["Amazon Kinesis Data Streams", "Amazon Kinesis Video Streams"]);
  });
  it("puts what is called like the search first, and what only is of that kind or has it in an id last", () => {
    const found = (query: string) => bestFirst(libraryOrder(catalog).filter((s) => matchesSearch(s, query)), query).map((s) => labelForService(s.resource_type));
    expect(found("vpc")[0]).toBe("VPC");
    expect(found("subnet")[0]).toBe("Subnet");
    expect(found("load balancer")[0]).toBe("Elastic Load Balancing");
    expect(found("lambda")[0]).toBe("AWS Lambda");
    expect(found("rds")[0]).toBe("Amazon RDS");
    expect(found("")).toEqual(libraryOrder(catalog).map((s) => labelForService(s.resource_type)));
  });
  it("calls an endpoint what it is, because a gateway endpoint does not use AWS PrivateLink", () => {
    expect(labelForService("aws_vpc_endpoint")).toBe("VPC endpoint");
  });
  it("offers Kinesis Video Streams and File Cache", () => {
    expect(catalog.filter((s) => matchesSearch(s, "kinesis video") || matchesSearch(s, "file cache")).map((s) => s.resource_type).sort()).toEqual(["aws_fsx_file_cache", "aws_kinesis_video_stream"]);
  });
});

describe("a service that AWS has ended or will end", () => {
  it("says so in the server's words, with the page", () => {
    const line = renderToStaticMarkup(<AvailabilityLine availability={ended} />);
    expect(line).toContain("AWS ended this service on September 30, 2026.");
    expect(line).toContain(`href="${source.url}"`);
    const note = renderToStaticMarkup(<AvailabilityNote availability={ending} />);
    expect(note).toContain("AWS ends this service on March 31, 2027.");
    expect(note).toContain("It takes no new customers.");
    expect(note).toContain("You can still draw it");
    expect(note).toContain(source.quote);
  });
  it("says whose page the link leads to, read from the address", () => {
    const words = (url: string) => renderToStaticMarkup(<AvailabilityLine availability={{ ...ended, sources: [{ ...source, url }] }} />);
    expect(words(source.url)).toContain("AWS page");
    expect(words("https://learn.microsoft.com/en-us/azure/dns/dns-alias")).toContain("Azure page");
  });
  it("says nothing about any other service", () => {
    expect(renderToStaticMarkup(<><AvailabilityLine /><AvailabilityNote /></>)).toBe("");
  });
});
