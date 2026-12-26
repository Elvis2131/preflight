import { describe, expect, it } from "vitest";
import { attachedResources, configurationSpecs, outsideIn, replaceAttachment, settableSpecs, visibleServiceNodes, type ServiceNode, type ServiceEdge } from "./serviceConfiguration";
import { serialize } from "./serialize";

const node = (id: string, serviceID: string, nodeType: ServiceNode["data"]["nodeType"]): ServiceNode => ({ id, type: "golden", position: { x: 500, y: 500 }, data: { label: id, serviceID, nodeType, capability: {} } });
const edge = (source: string, target: string, edgeType: "depends_on" | "contained_in" | "authenticates_via"): ServiceEdge => ({ id: source + target, source, target, data: { edgeType } });
const app = node("app", "aws_instance", "compute");
const other = node("other", "aws_instance", "compute");
const sg = node("sg", "aws_security_group", "network_boundary");
const role = node("role", "aws_iam_role", "identity");
const oldRole = node("old", "aws_iam_role", "identity");
const subnet = node("subnet", "aws_subnet", "network_boundary");
const group = node("group", "aws_db_subnet_group", "network_boundary");
const db = node("db", "aws_db_instance", "managed_database");
const nodes = [app, other, sg, role, oldRole, subnet, group, db];

describe("service attributes backed by graph relationships", () => {
  it("removes a security-group assignment without deleting the shared group or another service's assignment", () => {
    const spec = configurationSpecs(app).find((s) => s.id === "security_groups")!;
    const edges = [edge("app", "sg", "depends_on"), edge("other", "sg", "depends_on"), edge("app", "db", "depends_on")];
    const next = replaceAttachment("app", spec, [], nodes, edges);
    expect(next).toEqual(edges.slice(1));
    expect(nodes).toContain(sg);
  });

  it("assigns one real IAM role, rejects incompatible resources, and preserves other dependencies", () => {
    const spec = configurationSpecs(app).find((s) => s.id === "iam_role")!;
    const edges = [edge("app", "old", "authenticates_via"), edge("app", "db", "depends_on")];
    const next = replaceAttachment("app", spec, ["sg", "role", "old"], nodes, edges);
    expect(attachedResources("app", spec, nodes, next).map((n) => n.id)).toEqual(["role"]);
    expect(next).toContain(edges[1]);
    expect(serialize(nodes, next).edges).toContainEqual(expect.objectContaining({ type: "authenticates_via", from: "app", to: "role" }));
  });

  it("replaces network controls without disturbing other subnet dependencies", () => {
    const table = node("table", "aws_route_table", "network_boundary");
    const acl = node("acl", "aws_network_acl", "network_boundary");
    const subnetSpec = configurationSpecs(subnet).find((s) => s.id === "route_table")!;
    const edges = [edge("subnet", "table", "depends_on"), edge("subnet", "acl", "depends_on")];
    expect(replaceAttachment("subnet", subnetSpec, [], [...nodes, table, acl], edges)).toEqual([edges[1]]);
  });

  it("attaches gateways in the correct direction while preserving the shared network", () => {
    const vpc = node("vpc", "aws_vpc", "network_boundary");
    const gateway = node("gateway", "aws_internet_gateway", "network_boundary");
    const spec = configurationSpecs(vpc)[0];
    const next = replaceAttachment(vpc.id, spec, [gateway.id], [vpc, gateway], []);
    expect(serialize([vpc, gateway], next).edges).toEqual([{ id: "setting:internet_gateway:gateway:vpc", from: "gateway", to: "vpc", type: "contained_in" }]);
    expect(attachedResources(vpc.id, spec, [vpc, gateway], next)).toEqual([gateway]);
  });

  it("puts a private endpoint in route tables or in subnets, whichever its type uses", () => {
    const table = node("table", "aws_route_table", "network_boundary");
    const endpoint = (type?: string): ServiceNode => {
      const n = node("endpoint", "aws_vpc_endpoint", "network_boundary");
      return { ...n, data: { ...n.data, serviceSettings: type ? { vpc_endpoint_type: type } : undefined } };
    };
    const ids = (type?: string) => configurationSpecs(endpoint(type)).map((s) => s.id);
    expect(ids("Gateway")).toEqual(["vpc", "route_tables"]);
    expect(ids("Interface")).toEqual(["subnets", "security_groups"]);
    expect(ids()).toEqual(["vpc", "route_tables", "subnets", "security_groups"]);

    const spec = configurationSpecs(endpoint("Gateway")).find((s) => s.id === "route_tables")!;
    const next = replaceAttachment("endpoint", spec, [table.id], [endpoint("Gateway"), table], []);
    expect(serialize([endpoint("Gateway"), table], next).edges).toEqual([{ id: "setting:route_tables:endpoint:table", from: "endpoint", to: "table", type: "depends_on" }]);
  });

  it("asks for no subnet and no security group where a service has none, and still shows one the design gives", () => {
    const table = node("table", "aws_dynamodb_table", "managed_database");
    // Which services these are is what the server's catalogue says. Without it nothing is claimed.
    const page = { url: "https://docs.aws.amazon.com/a", quote: "a", checked: "2026-12-25" };
    const outside = outsideIn([{ resource_type: "aws_dynamodb_table", node_type: "managed_database", capability_level: "UNMODELED", outside_network: [page] }]);
    expect(settableSpecs(table, [table, sg], [], outside)).toEqual([]);
    expect(settableSpecs(table, [table, sg], [edge("table", "sg", "depends_on")], outside).map((s) => s.id)).toEqual(["security_groups"]);
    expect(settableSpecs(db, nodes, [], outside)).toEqual(configurationSpecs(db));
    expect(settableSpecs(table, [table, sg], [], outsideIn([]))).toEqual(configurationSpecs(table));
  });

  it("shows the network while it is switched on, and of the other parts the ones that were put on the drawing", () => {
    const seen = (list: ServiceNode[], network: boolean) => visibleServiceNodes(list, network).map((n) => n.id);
    expect(seen(nodes, false)).toEqual(["app", "other", "db"]);
    expect(seen(nodes, true)).toEqual(["app", "other", "subnet", "db"]);
    const put = nodes.map((n) => ({ ...n, data: { ...n.data, placedOnCanvas: true } }));
    expect(seen(put, true)).toEqual(nodes.map((n) => n.id));
    expect(seen(put, false)).not.toContain("subnet");
  });
});
