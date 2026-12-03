// Run with: node --test internal/app/adminui/config-form.test.js
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const test = require("node:test");

// The renderer only needs these DOM operations. No browser/YAML library is
// required to verify that reading a form preserves its configuration values.
class Element {
  constructor(tag) { this.tag = tag; this.children = []; this.attributes = {}; this.value = ""; }
  appendChild(child) { this.children.push(child); child.parent = this; }
  replaceChildren() { this.children = []; }
  setAttribute(name, value) { this.attributes[name] = value; }
  addEventListener() {}
  remove() { this.parent.children.splice(this.parent.children.indexOf(this), 1); }
}

function setup() {
  const sandbox = {window: {}, document: {createElement: tag => new Element(tag)}};
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, "assets/config-form.js"), "utf8"), sandbox);
  const container = new Element("div");
  return {container, render: (schema, values) => sandbox.window.WebhookConfigurationForm.render(container, schema, values)};
}

function find(node, label) {
  if (node.attributes["aria-label"] === label) { return node; }
  for (const child of node.children) { const found = find(child, label); if (found) { return found; } }
}

const text = {kind: "string"};
const list = item => ({kind: "list", item});
const object = fields => ({kind: "object", fields});
const schema = {
  port: {kind: "integer"}, admin: {kind: "boolean"}, "admin-jwt-secret": text,
  "max-body-size": {kind: "integer"}, hooks: list(text), ip: text,
  network: object({mode: text, hub: object({nodes: list(object({id: text})), agent_groups: {kind: "map", item: list(text)}})})
};

test("unchanged forms preserve omitted, false, zero, empty and null values", () => {
  const {render} = setup();
  const form = render(schema, {
    port: "0", admin: "false", "admin-jwt-secret": "", "max-body-size": "9007199254740993", hooks: [],
    network: {mode: "hub", hub: {nodes: [null, {id: "edge"}], agent_groups: {empty: null, release: ["edge", null]}}}
  });
  assert.equal(JSON.stringify(form.changes()), '{"changes":{},"unset":[]}');
});

test("editing a sibling preserves null list items and map values", () => {
  const {container, render} = setup();
  const form = render(schema, {
    network: {mode: "hub", hub: {nodes: [null, {id: "edge"}], agent_groups: {empty: null, release: ["edge", null]}}}
  });
  find(container, "节点 ID（network.hub.nodes[1].id）").value = "edge-updated";
  const result = JSON.parse(JSON.stringify(form.changes()));
  assert.deepEqual(result, {changes: {network: {mode: "hub", hub: {
    nodes: [null, {id: "edge-updated"}], agent_groups: {empty: null, release: ["edge", null]}
  }}}, unset: []});
});
