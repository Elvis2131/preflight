import ts from "typescript";
import { describe, it, expect } from "vitest";
import { NODE_TYPES } from "./goldenVocabulary";

// PC-104's own acceptance criterion, as a test: "no verdict/cost/fault computation exists
// client-side". Every non-test source file in this app is scanned (Vite's ?raw glob — no
// Node fs, same reason JourneyPanel.test.ts uses ?raw) for the shapes such computation
// would take. The workspace holds UI state only: it displays what the server computed
// (verdict, severed paths, utilisation, cost, delta, connection answers) and never derives any of it.
const sources = import.meta.glob(["./**/*.{ts,tsx,js,jsx,mjs,json}", "!./**/*.test.ts", "!./**/*.test.tsx"], {
  query: "?raw",
  import: "default",
  eager: true,
}) as Record<string, string>;

// Each rule: a name and a pattern that would only appear if this app were deriving the
// thing itself. They are deliberately about shape (function names, assignments into
// server-owned fields, arithmetic on server numbers), not about words that legitimately
// appear in displayed text.
export const RULES: Array<{ name: string; pattern: RegExp }> = [
  { name: "a function that computes a verdict/severity/blast radius/fault result", pattern: /(function\s+|const\s+)(compute|derive|calc(ulate)?)(Verdict|Severity|BlastRadius|Cascade|Severed|Survivors?|Impact|Likelihood)\b/i },
  { name: "a function that computes cost", pattern: /(function\s+|const\s+)(compute|derive|calc(ulate)?)(Cost|Price|Monthly)\w*/i },
  { name: "a function that computes flow/load/utilisation/latency", pattern: /(function\s+|const\s+)(compute|derive|calc(ulate)?)(Flow|Load|Utili[sz]ation|Latency|Reachab\w*)\b/i },
  { name: "arithmetic that rebuilds a utilisation ratio", pattern: /(offered|Offered)\w*\s*\/\s*\w*([Cc]apacity)|\w*([Cc]apacity)\w*\s*\/\s*\w*(offered|Offered)/ },
  { name: "assigning into a server-owned verdict field", pattern: /\.(verdict|severed_paths|cascade|Utilization|OfferedRPS|assurance_delta|scorecard)\s*=[^=]/ },
  { name: "a composite score (CLAUDE.md §10: per-dimension, never a single number)", pattern: /(architecture|assurance|overall)[_ ]?score/i },
  { name: "React Flow's isValidConnection callback, which refuses a connection in the browser", pattern: /\bisValidConnection\b/ },
];

// ---- Rules about which services go together (ADR-009) -----------------------------------------------------------
// Only core.CheckConnection says that, from cited data. These read the syntax tree, because a list of services is
// fine (the palette) and a list of pairs of services is not, and the two differ in structure, not in words.

const SERVICE_ID = "(?:aws|azurerm)_service:[\\w-]+|(?:aws|azurerm)_\\w+";
const NODE_TYPE = NODE_TYPES.join("|");
type Family = "service" | "node type";
const familyOf = (word: string): Family | undefined =>
  new RegExp(`^(?:${SERVICE_ID})$`).test(word) ? "service" : new RegExp(`^(?:${NODE_TYPE})$`).test(word) ? "node type" : undefined;
// "aws_lb->aws_lambda_function": two of a kind and nothing else but what separates them.
const PAIR_IN_A_STRING = [SERVICE_ID, NODE_TYPE].map((one) => new RegExp(`^(?:${one})\\s*[^\\w\\s]*\\s*(?:to\\s+)?(?:${one})$`));

// The evaluator's answers, and what testing a design makes of them.
const VERDICTS = new Set(["possible", "no_documented_path", "not_supported", "not_assessable", "not_traffic",
  "no_documented_way", "makes_sense_network_not_checked", "problems_found", "could_not_check_everything", "all_connections_work"]);
const LOOKUPS = new Set(["has", "get", "includes", "indexOf", "startsWith", "endsWith"]);
const DECIDES = /^(\w*([cC]an|[mM]ay|[aA]llows?|[aA]llowed|[vV]alid|[vV]alidate|[fF]orbids?|[pP]ermits?|[eE]valuate|[jJ]udge)([A-Z]\w*)?Connect|\w*[cC]onnect(ion|able)?(Verdict|Allowed|Valid|Possible|Supported))/;

const PAIR_TABLE = "a table of which services go together";
const PAIR_CONDITION = "a condition on both ends of a connection";
const MADE_VERDICT = "a connection verdict made in the browser";
const DECIDING_NAME = "a function that decides whether a connection is allowed";

// constants is what each name of the file being read stands for, so that a table is seen through the names in it.
let constants = new Map<string, ts.Expression | undefined>();

function readConstants(file: ts.SourceFile): void {
  constants = new Map();
  const visit = (n: ts.Node): void => {
    if (ts.isVariableDeclaration(n) && ts.isIdentifier(n.name) && n.initializer) {
      constants.set(n.name.text, constants.has(n.name.text) ? undefined : n.initializer); // two of a name: either could be meant
    }
    n.forEachChild(visit);
  };
  visit(file);
}

// inner strips what does not change a value: parentheses, "as const" and "satisfies".
function inner(node: ts.Node): ts.Node {
  while (ts.isParenthesizedExpression(node) || ts.isAsExpression(node) || ts.isSatisfiesExpression(node)) node = node.expression;
  return node;
}

function outer(node: ts.Node): ts.Node {
  while (ts.isParenthesizedExpression(node.parent) || ts.isAsExpression(node.parent) || ts.isSatisfiesExpression(node.parent)) node = node.parent;
  return node;
}

// words lists every service id or node type written as data inside a literal, keys included. through holds the names
// already followed, because a constant can mention itself.
function words(node: ts.Node, through: string[] = []): string[] {
  node = inner(node);
  const next = (n: ts.Node) => words(n, through);
  if (ts.isIdentifier(node)) {
    const value = through.includes(node.text) ? undefined : constants.get(node.text);
    return value ? words(value, [...through, node.text]) : [];
  }
  if (ts.isStringLiteralLike(node)) return familyOf(node.text) ? [node.text] : [];
  if (ts.isArrayLiteralExpression(node)) return node.elements.flatMap(next);
  if (ts.isNewExpression(node)) return (node.arguments ?? []).flatMap(next);
  if (ts.isObjectLiteralExpression(node)) return node.properties.flatMap((p) => ts.isPropertyAssignment(p) ? [...next(p.initializer), ...keyWord(p)] : []);
  return [];
}

function keyWord(p: ts.PropertyAssignment): string[] {
  if (ts.isComputedPropertyName(p.name)) return oneWord(p.name.expression);
  return (ts.isIdentifier(p.name) || ts.isStringLiteralLike(p.name)) && familyOf(p.name.text) ? [p.name.text] : [];
}

// oneWord is the service or node type an expression is, if it is just that.
function oneWord(node: ts.Node): string[] {
  const value = inner(node);
  const literal = ts.isIdentifier(value) ? constants.get(value.text) : value;
  return literal && ts.isStringLiteralLike(inner(literal)) ? words(literal) : [];
}

const ofFamily = (found: string[], family: Family) => new Set(found.filter((w) => familyOf(w) === family));
const FAMILIES: Family[] = ["service", "node type"];
const twoOfAKind = (ends: string[][]) => FAMILIES.some((f) => ends.filter((e) => ofFamily(e, f).size > 0).length > 1);

// goesWith reports whether key is given others of its kind, or a list with itself in it: { cache: ["cache"] }.
function goesWith(key: string[], value: ts.Node): boolean {
  if (key.length === 0) return false;
  const list = ts.isNewExpression(inner(value)) ? (inner(value) as ts.NewExpression).arguments?.[0] : value;
  if (list && ts.isArrayLiteralExpression(inner(list)) && (inner(list) as ts.ArrayLiteralExpression).elements.some((e) => oneWord(e)[0] === key[0])) return true;
  return [...ofFamily(words(value), familyOf(key[0])!)].some((w) => w !== key[0]);
}

const START = /^(from|src|source)/i, END = /^(to|dst|dest|target)/i;

function isPairTable(node: ts.Node): boolean {
  if (ts.isStringLiteralLike(node)) return PAIR_IN_A_STRING.some((p) => p.test(node.text));
  // { aws_lb: ["aws_lambda_function"] }
  if (ts.isPropertyAssignment(node)) return goesWith(keyWord(node), node.initializer);
  // allowed["aws_lb"] = ["aws_lambda_function"]
  if (ts.isBinaryExpression(node) && node.operatorToken.kind === ts.SyntaxKind.EqualsToken && ts.isElementAccessExpression(node.left)) {
    return goesWith(oneWord(node.left.argumentExpression), node.right);
  }
  // allow("aws_lb", "aws_lambda_function"), allowed.set("aws_lb", ["aws_lambda_function"])
  if (ts.isCallExpression(node)) return twoOfAKind(node.arguments.map((a) => words(a)));
  // [["aws_lb", "aws_lambda_function"], ...]
  if (ts.isArrayLiteralExpression(node) && ts.isArrayLiteralExpression(outer(node).parent)) return twoOfAKind(node.elements.map((e) => words(e)));
  // { from: "aws_lb", to: "aws_lambda_function" }
  if (ts.isObjectLiteralExpression(node)) {
    const end = (name: RegExp) => node.properties.flatMap((p) => ts.isPropertyAssignment(p) && name.test(p.name.getText()) ? words(p.initializer) : []);
    if (twoOfAKind([end(START), end(END)])) return true;
    const values = node.properties.flatMap((p) => ts.isPropertyAssignment(p) && keyWord(p).length === 0 && !ts.isObjectLiteralExpression(inner(p.initializer)) ? [words(p.initializer)] : []);
    return FAMILIES.some((f) => values.filter((v) => ofFamily(v, f).size > 0).length > 1);
  }
  return false;
}

// A Test asks whether something is one service: x === "aws_lb", ["aws_lb"].includes(x), case "aws_lb". negated is set
// when it asks whether it is not.
interface Test { subject: string; family: Family; negated?: boolean }

const EQUAL = [ts.SyntaxKind.EqualsEqualsEqualsToken, ts.SyntaxKind.EqualsEqualsToken];
const NOT_EQUAL = [ts.SyntaxKind.ExclamationEqualsEqualsToken, ts.SyntaxKind.ExclamationEqualsToken];

function testsIn(node: ts.Node): Test[] {
  const out: Test[] = [];
  const add = (subject: ts.Node, values: ts.Node, negated: boolean) => {
    for (const f of FAMILIES) if (ofFamily(words(values), f).size > 0) out.push({ subject: inner(subject).getText(), family: f, negated });
  };
  const visit = (n: ts.Node, not: boolean): void => {
    if (ts.isFunctionLike(n)) return;
    if (ts.isPrefixUnaryExpression(n) && n.operator === ts.SyntaxKind.ExclamationToken) return visit(n.operand, !not);
    if (ts.isBinaryExpression(n) && [...EQUAL, ...NOT_EQUAL].includes(n.operatorToken.kind)) {
      const negated = NOT_EQUAL.includes(n.operatorToken.kind) !== not;
      add(n.left, n.right, negated);
      add(n.right, n.left, negated);
    }
    if (ts.isCallExpression(n) && ts.isPropertyAccessExpression(n.expression) && LOOKUPS.has(n.expression.name.text) && n.arguments[0]) {
      add(n.arguments[0], n.expression.expression, not); // ["aws_lb"].includes(x)
      add(n.expression.expression, n.arguments[0], not); // x.startsWith("aws_lb")
    }
    n.forEachChild((child) => visit(child, not));
  };
  visit(node, false);
  return out;
}

// leaves reports whether nothing after a statement runs once it has.
function leaves(node: ts.Statement): boolean {
  if (ts.isBlock(node)) return node.statements.some(leaves);
  return ts.isReturnStatement(node) || ts.isThrowStatement(node) || ts.isContinueStatement(node) || ts.isBreakStatement(node);
}

// conditionsAround lists what has to hold for node to be reached, inside its own function.
function conditionsAround(node: ts.Node): Test[] {
  const out: Test[] = [];
  for (let child = node, n = node.parent; n && !ts.isFunctionLike(child); child = n, n = n.parent) {
    if (ts.isIfStatement(n) && child !== n.expression) out.push(...testsIn(n.expression));
    if (ts.isConditionalExpression(n) && child !== n.condition) out.push(...testsIn(n.condition));
    if (ts.isBinaryExpression(n) && n.operatorToken.kind === ts.SyntaxKind.AmpersandAmpersandToken && child === n.right) out.push(...testsIn(n.left));
    // Past "it is not X or", and past "if it is not X, return", it is X.
    if (ts.isBinaryExpression(n) && n.operatorToken.kind === ts.SyntaxKind.BarBarToken && child === n.right) out.push(...testsIn(n.left).filter((t) => t.negated));
    if (ts.isBlock(n) || ts.isSourceFile(n) || ts.isCaseOrDefaultClause(n)) {
      for (const before of n.statements.slice(0, n.statements.indexOf(child as ts.Statement))) {
        if (ts.isIfStatement(before) && leaves(before.thenStatement)) out.push(...testsIn(before.expression).filter((t) => t.negated));
      }
    }
    if (ts.isCaseClause(n) && child !== n.expression) {
      for (const f of FAMILIES) if (ofFamily(words(n.expression), f).size > 0) out.push({ subject: n.parent.parent.expression.getText(), family: f });
    }
  }
  return out;
}

function isPairCondition(node: ts.Node): boolean {
  const isTest = ts.isBinaryExpression(node) || ts.isCallExpression(node) || ts.isCaseClause(node);
  if (!isTest) return false;
  const own = ts.isCaseClause(node)
    ? FAMILIES.filter((f) => ofFamily(words(node.expression), f).size > 0).map((family) => ({ subject: node.parent.parent.expression.getText(), family }))
    : ts.isBinaryExpression(node) && [ts.SyntaxKind.AmpersandAmpersandToken, ts.SyntaxKind.BarBarToken].includes(node.operatorToken.kind) ? [] : testsIn(node);
  if (own.length === 0) return false;
  const around = conditionsAround(node);
  return own.some((t) => around.some((a) => a.family === t.family && a.subject !== t.subject));
}

// makesVerdict is true for a verdict word that becomes a value. Comparing with one, looking one up and naming one as a
// key are how the canvas shows the server's answer.
function makesVerdict(node: ts.Node): boolean {
  if (!ts.isStringLiteralLike(node) || !VERDICTS.has(node.text)) return false;
  const at = outer(node), p = at.parent;
  if (ts.isLiteralTypeNode(p) || ts.isArrayLiteralExpression(p) || ts.isCaseClause(p) || ts.isElementAccessExpression(p) || ts.isComputedPropertyName(p)) return false;
  if (ts.isPropertyAssignment(p)) return p.name !== at;
  if (ts.isBinaryExpression(p)) return [ts.SyntaxKind.EqualsToken, ts.SyntaxKind.QuestionQuestionToken, ts.SyntaxKind.BarBarToken, ts.SyntaxKind.AmpersandAmpersandToken].includes(p.operatorToken.kind);
  if (ts.isCallExpression(p)) return !(ts.isPropertyAccessExpression(p.expression) && LOOKUPS.has(p.expression.name.text));
  return true;
}

const decides = (n: ts.Node) => (ts.isFunctionLike(n) || ts.isVariableDeclaration(n) || ts.isPropertyAssignment(n)) && !!n.name && DECIDES.test(n.name.getText());

function connectionRules(path: string, text: string): string[] {
  const found = new Set<string>();
  const kind = path.endsWith(".json") ? ts.ScriptKind.JSON : path.endsWith(".ts") ? ts.ScriptKind.TS : ts.ScriptKind.TSX;
  const file = ts.createSourceFile(path, text, ts.ScriptTarget.Latest, true, kind);
  readConstants(file);
  const visit = (n: ts.Node): void => {
    if (decides(n)) found.add(DECIDING_NAME);
    if (isPairTable(n)) found.add(PAIR_TABLE);
    if (isPairCondition(n)) found.add(PAIR_CONDITION);
    if (makesVerdict(n)) found.add(MADE_VERDICT);
    n.forEachChild(visit);
  };
  visit(file);
  return [...found];
}

function violations(files: Record<string, string>): string[] {
  const out: string[] = [];
  for (const [path, text] of Object.entries(files)) {
    // Comments may talk ABOUT these things (this file's own header does); only code counts.
    const code = text.replace(/\/\*[\s\S]*?\*\//g, "").replace(/(^|[^:])\/\/.*$/gm, "$1");
    for (const r of RULES) {
      if (r.pattern.test(code)) out.push(`${path}: ${r.name}`);
    }
    for (const name of connectionRules(path, text)) out.push(`${path}: ${name}`);
  }
  return out;
}

describe("no verdict, cost, or fault computation client-side (PC-104)", () => {
  it("scans a real set of source files", () => {
    expect(Object.keys(sources).length).toBeGreaterThan(10);
    expect(Object.keys(sources).some((p) => p.endsWith("/App.tsx"))).toBe(true);
    expect(Object.keys(sources).some((p) => p.includes("/analyze/"))).toBe(true);
  });

  it("finds none in any source file", () => {
    expect(violations(sources)).toEqual([]);
  });

  // Negative control: the same scan MUST flag each forbidden shape when it is injected,
  // otherwise "none found" above could just mean the patterns never match anything.
  it("flags every forbidden shape when one is injected (negative control)", () => {
    const injected: Record<string, string> = {
      a: "function computeVerdict(x) { return x }",
      b: "const deriveCost = () => 1",
      c: "function computeUtilization(l) { return l.OfferedRPS / l.capacity }",
      d: "const ratio = offeredRPS / declaredCapacity",
      e: "simSummary.verdict = 'unaffected'",
      f: "const architectureScore = 87",
    };
    const flagged = violations(injected).map((v) => v.split(":")[0]);
    for (const k of Object.keys(injected)) expect(flagged, k).toContain(k);
  });

  it("does not flag the same words in a comment", () => {
    expect(violations({ x: "// function computeVerdict() — documented as forbidden\n/* offeredRPS / capacity */" })).toEqual([]);
  });
});

describe("no rule about which services can connect (ADR-009)", () => {
  it.each([
    ["services by service", `const ALLOWED = { aws_lambda_function: ["aws_sqs_queue", "aws_dynamodb_table"] }`],
    ["services by service, one each", `const TARGETS = { aws_cloudwatch_event_rule: "aws_lambda_function" } as const`],
    ["sets by service", `const ALLOWED: Record<string, Set<string>> = { "aws_lb": new Set(["aws_instance"]) }`],
    ["a verdict by service by service", `const TABLE = { aws_db_instance: { aws_dynamodb_table: "amber" } }`],
    ["objects by service", `const TABLE = { aws_db_instance: [{ to: "aws_dynamodb_table", ok: false }] }`],
    ["a computed key", `const TABLE = { ["aws_lb"]: ["aws_instance"] }`],
    ["pairs", `const NEVER = [["aws_db_instance", "aws_dynamodb_table"], ["aws_lb", "aws_dynamodb_table"]]`],
    ["a map", `const ALLOWED = new Map([["aws_lb", ["aws_lambda_function"]]])`],
    ["rows", `const RULES = [{ from: "aws_lb", to: "aws_lambda_function" }]`],
    ["rows of lists", `const RULE = { source: ["aws_lb"], target: ["aws_instance", "aws_lambda_function"], ok: true }`],
    ["pairs in strings", `const ALLOWED = new Set(["aws_lb->aws_lambda_function"])`],
    ["pairs in strings, in words", `const ALLOWED = ["aws_service:athena to aws_s3_bucket"]`],
    ["Azure services", `const ALLOWED = { azurerm_kubernetes_cluster: ["azurerm_mssql_database"] }`],
    ["component types by component type", `const ALLOWED: Record<NodeType, NodeType[]> = { compute: ["managed_database", "cache"] }`],
    ["pairs of component types", `const ALLOWED = [["compute", "queue/stream"], ["load_balancer", "compute"]]`],
    ["pairs of component types in strings", `const ALLOWED = ["queue/stream>compute"]`],
    ["a component type with itself", `const NEVER: Partial<Record<NodeType, NodeType[]>> = { managed_database: ["managed_database"], cache: ["cache"] }`],
    ["a pair of the same", `const NEVER = [["aws_db_instance", "aws_db_instance"]]`],
    ["named services", `const LB = "aws_lb"; const FN = "aws_lambda_function"; const ALLOWED = { [LB]: [FN] }`],
    ["pairs of named services", `const LB = "aws_lb", FN = "aws_lambda_function"; const ALLOWED = [[LB, FN]]`],
    ["a named list", `const BEHIND_AN_ALB = ["aws_instance", "aws_lambda_function"]; const ALLOWED = { aws_lb: BEHIND_AN_ALB }`],
    ["filled in later", `const allowed = {}; allowed["aws_lb"] = ["aws_lambda_function"]`],
    ["a map filled in later", `const allowed = new Map(); allowed.set("aws_lb", ["aws_lambda_function"])`],
    ["one call per pair", `const RULES = [allow("aws_lb", "aws_lambda_function"), never("aws_db_instance", "aws_dynamodb_table")]`],
    ["rows with nested ends", `const RULES = [{ from: "aws_lb", to: { service: "aws_lambda_function" } }]`],
  ])("flags a table: %s", (_, code) => {
    expect(violations({ x: code })).toEqual([`x: ${PAIR_TABLE}`]);
  });

  it.each([
    ["both ends in one condition", `if (source.serviceID === "aws_db_instance" && target.serviceID === "aws_dynamodb_table") warn()`],
    ["a nested if", `function f(s, t) { if (s === "aws_lb") { if (t !== "aws_lambda_function") return "no"; } }`],
    ["a conditional", `const ok = s === "aws_lb" ? t === "aws_lambda_function" : true`],
    ["a switch", `function f(s, t) { switch (s) { case "aws_lb": return t === "aws_lambda_function"; } }`],
    ["two switches", `function f(s, t) { switch (s) { case "aws_lb": switch (t) { case "aws_instance": return true; } } }`],
    ["membership", `const ok = ["aws_db_instance"].includes(s) && ["aws_lambda_function"].includes(t)`],
    ["component types", `const ok = s.nodeType === "managed_database" && t.nodeType === "managed_database"`],
    ["a named list of targets", `const TARGETS = new Set(["aws_sqs_queue", "aws_dynamodb_table"]); const ok = (s, t) => s !== "aws_lambda_function" || TARGETS.has(t)`],
    ["either end is another", `if (s !== "aws_lb" || t !== "aws_lambda_function") warn()`],
    ["an early return", `function ok(s, t) { if (s !== "aws_lb") return true; return t === "aws_lambda_function"; }`],
    ["an early return for what is not in a list", `function ok(s, t) { if (!["aws_lb"].includes(s)) { return true; } return t === "aws_lambda_function"; }`],
    ["the start of a name", `if (s.startsWith("aws_db_instance") && t.startsWith("aws_dynamodb_table")) warn()`],
  ])("flags a condition: %s", (_, code) => {
    expect(violations({ x: code })).toEqual([`x: ${PAIR_CONDITION}`]);
  });

  it.each([
    ["returned", `function f(x) { return x ? "possible" : "no_documented_path" }`],
    ["returned as is", `function f() { return "not_supported" as const }`],
    ["stored", `const answer = { verdict: "possible" }`],
    ["assigned", `let v; v = "not_assessable"`],
    ["set", `setAnswer("no_documented_path")`],
    ["made up when the server says nothing", `const v = check?.verdict ?? "not_assessable"`],
    ["passed on", `const b = <Badge verdict="possible" />`],
    ["for the whole design", `const status = paths.every((p) => p.ok) ? "all_connections_work" : "problems_found"`],
  ])("flags a verdict: %s", (_, code) => {
    expect(violations({ x: code })).toEqual([`x: ${MADE_VERDICT}`]);
  });

  it.each([
    `const flow = <ReactFlow nodes={nodes} isValidConnection={(c) => c.source !== c.target} />`,
    `<Handle type="target" isValidConnection={check} />`,
    `const props = { isValidConnection: () => true }`,
    `function canConnect(a, b) { return lookup(a, b) }`,
    `const isAllowedConnection = (a, b) => rules[a](b)`,
    `const validateConnection = (c) => c`,
    `function connectionVerdict(a, b) { return table[a][b] }`,
    `function isConnectionAllowed(a, b) { return true }`,
    `const rules = { canConnect(a, b) { return true } }`,
    `const rules = { canConnect: (a, b) => true }`,
  ])("flags a callback that decides: %s", (code) => {
    expect(violations({ x: code })).not.toEqual([]);
  });

  it("flags a table kept in a data file", () => {
    expect(violations({ "rules.json": `{ "aws_lb": ["aws_lambda_function"] }` })).toEqual([`rules.json: ${PAIR_TABLE}`]);
  });

  // What the canvas does today, and has to do to show the server's answer.
  it.each([
    ["a list of services", `const PARTS = new Set(["aws_vpc", "aws_subnet", "aws_security_group"])`],
    ["facts about each service", `const SIZE = { aws_vpc: { width: 560 }, aws_subnet: { width: 260 } }; const ICON = { compute: "compute.svg" }`],
    ["the component type of each service", `const SERVICES = [{ resource_type: "aws_lb", node_type: "load_balancer" }, { resource_type: "aws_sqs_queue", node_type: "queue/stream" }]; const T = [["aws_lb", "load_balancer"]]`],
    ["a component that is one of several services", `const network = (n) => n.serviceID === "aws_vpc" || n.serviceID === "aws_subnet"`],
    ["a service checked twice", `const s = service === "aws_vpc" ? a : service === "aws_subnet" ? b : c`],
    ["a component type and its service", `if (n.nodeType === "network_boundary" && n.serviceID === "aws_security_group") show()`],
    ["words for each verdict", `const WORDS = { possible: "Works", "not_supported": "Not supported" }; const M = new Map([["possible", words]])`],
    ["reading the server's verdict", `const warned = check.verdict === "no_documented_path" || ["not_supported"].includes(check.verdict) || WORDS["possible"]`],
    ["choosing words by verdict", `function label(v) { switch (v) { case "possible": return "Works"; default: return "Could not check" } }`],
    ["the verdict's type", `type Verdict = "possible" | "not_traffic"; let v: "not_assessable" | undefined`],
    ["the server's options", `options.filter((o) => o.recommended).map((o) => o.edge_type)`],
    ["the callbacks React Flow needs", `const onConnect = useCallback((connection) => open(connection), []); const canvasConnection = 1; const connectionLabel = (v) => WORDS[v]`],
    ["settings of each component type", `const FIELDS = { compute: [{ key: "instance_type", kind: "compute" }], cache: [{ key: "node_type", kind: "cache" }] }`],
    ["either of two components being a service", `const touchesVPC = s.serviceID === "aws_vpc" || t.serviceID === "aws_vpc"`],
    ["leaving early for one component", `function label(n) { if (n.serviceID !== "aws_vpc") return ""; return n.serviceID === "aws_subnet" ? "a" : "b" }`],
    ["asking the server", `async function check() { const answer = await deriveCanvas(doc); show(answer.connections) }`],
    ["a pair in a comment", `// aws_lb -> aws_lambda_function is possible\nconst x = 1`],
    ["a pair in a sentence", `const help = "Add an aws_internet_gateway or aws_nat_gateway"`],
  ])("does not flag %s", (_, code) => {
    expect(violations({ x: code })).toEqual([]);
  });
});
