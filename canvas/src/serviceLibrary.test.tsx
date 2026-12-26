import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { AvailabilityLine, AvailabilityNote } from "./ServiceAvailabilityNote";
import { awsOnlyCatalog } from "./awsCatalog";
import { labelForService } from "./awsIcons";
import { libraryOrder, searchOrder } from "./serviceLibrary";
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
    expect(searchOrder(catalog, "app mesh").map((s) => s.resource_type)).toEqual(["aws_appmesh_mesh"]);
  });
  it("finds a renamed service under both names", () => {
    expect(labelForService("aws_service:devops-agent")).toBe("AWS Ops Agent");
    for (const query of ["ops agent", "devops agent"]) expect(searchOrder(catalog, query).map((s) => s.resource_type), query).toEqual(["aws_service:devops-agent"]);
  });
  it("tells the two kinds of Kinesis stream apart", () => {
    expect(searchOrder(catalog, "amazon kinesis").map((s) => labelForService(s.resource_type)).sort()).toEqual(["Amazon Kinesis Data Streams", "Amazon Kinesis Video Streams"]);
  });
  it("puts what is called like the search first, and what only is of that kind or has it in an id last", () => {
    const found = (query: string) => searchOrder(catalog, query).map((s) => labelForService(s.resource_type));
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
    expect(["kinesis video", "file cache"].flatMap((query) => searchOrder(catalog, query)).map((s) => s.resource_type)).toEqual(["aws_kinesis_video_stream", "aws_fsx_file_cache"]);
  });
});

describe("the order of what a search finds", () => {
  const found = (query: string) => searchOrder(awsOnlyCatalog([
    served("aws_vpc_endpoint", { also_called: ["AWS PrivateLink", "gateway endpoint"], searched_as: ["endpoint", "private access to S3"] }),
    served("aws_route53_resolver_endpoint", { searched_as: ["inbound endpoint"] }),
    served("aws_lb", { searched_as: ["ALB"] }), served("aws_nat_gateway", { searched_as: ["NAT"] }),
  ]), query).map((s) => labelForService(s.resource_type));
  it("puts a VPC endpoint first for the word endpoint, then the endpoints of Route 53 Resolver", () => {
    expect(found("endpoint").slice(0, 2)).toEqual(["VPC endpoint", "Route 53 Resolver endpoint"]);
  });
  it("finds it under the names AWS uses and the words people use", () => {
    for (const query of ["gateway endpoint", "privatelink", "Private access to S3", "private access"]) expect(found(query)[0], query).toBe("VPC endpoint");
    expect(found("alb")[0]).toBe("Elastic Load Balancing");
    expect(found(" NAT ")[0]).toBe("NAT gateway");
  });
  it("puts what is called exactly that before what only has it in its name", () => {
    expect(found("vpc")[0]).toBe("VPC");
    expect(found("amazon s3")[0]).toBe("Amazon S3");
  });
  it("finds what most of the words are about when nothing is called all of them", () => {
    expect(found("s3 endpoint")).toEqual(["VPC endpoint"]);
    expect(found("alb endpoint")).toEqual(expect.arrayContaining(["VPC endpoint", "Elastic Load Balancing"]));
    expect(found("private s3 access")).toEqual(["VPC endpoint"]);
    expect(found("endpoint zzz")[0]).toBe("VPC endpoint");
    expect(found("zzz xxx")).toEqual([]);
  });
  it("finds nothing for words nothing is called", () => expect(found("zzz")).toEqual([]));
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
