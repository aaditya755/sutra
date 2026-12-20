import { chromium } from "playwright-core";
import assert from "node:assert/strict";
// Use only the disposable Compose stack and its built-in development key.
const host = "http://lb:7233",
  ns = "ui-" + Date.now(),
  root = host + "/api/v1/namespaces/" + ns;
async function change(path, body, method = "POST") {
  const r = await fetch(root + path, {
    method,
    headers: {
      "Content-Type": "application/json",
      Authorization: "Bearer sutra_local_dev_admin_key",
    },
    body: JSON.stringify(body),
  });
  if (r.status !== 200) throw new Error(path + " status " + r.status);
  return r.json();
}
const key = (role) => change("/api-keys", { name: "UI test", role });
const viewer = await key("viewer");
for (const [name, action] of [
  ["watch", "metadata"],
  ["start", "start"],
])
  await change("/roles", {
    name: "custom:" + name,
    permissions: [action],
    queues: ["orders"],
    workflow_types: ["Invoice"],
  });
const watch = await key("custom:watch"),
  start = await key("custom:start");
for (const queue of ["orders", "returns"])
  await change("/workflows", {
    workflow_id: "hidden-" + queue,
    workflow_type: "Invoice",
    queue,
    input: "confidential",
  });
const browser = await chromium.launch({
  executablePath: "/usr/bin/chromium",
  args: ["--no-sandbox", "--disable-dev-shm-usage"],
});
try {
  const page = await browser.newPage();
  page.setDefaultTimeout(10000);
  const errors = [];
  page.on("pageerror", (err) => errors.push(err.message));
  const paths = [];
  page.on("request", (r) => {
    const p = new URL(r.url()).pathname;
    if (p.startsWith("/api/")) paths.push(p);
  });
  const button = (name) => page.getByRole("button", { name, exact: true });
  async function signIn(k) {
    await page.locator("#api-key").fill(k.key);
    await button("Sign in").click();
    await page.getByText("Workflow monitor", { exact: true }).waitFor();
  }
  await page.goto(host + "/sutra-con/console/settings");
  await signIn(viewer);
  await page.getByRole("cell", { name: "returns", exact: true }).waitFor();
  assert.equal(await page.locator("tbody tr").count(), 2);
  assert.doesNotMatch(
    await page.locator("body").innerText(),
    /hidden-|confidential/,
  );
  await button("Sign out").click();
  await signIn(watch);
  await page.getByRole("cell", { name: "orders", exact: true }).waitFor();
  assert.equal(await page.locator("tbody tr").count(), 1);
  assert.doesNotMatch(
    await page.locator("body").innerText(),
    /returns|hidden-|confidential/,
  );
  await change("/roles/custom:watch", undefined, "DELETE");
  await button("Refresh").click();
  await page.locator("#api-key").waitFor();
  console.log(
    "PASS viewer counts, scoped metadata, sign out and retirement refresh",
  );
  paths.length = 0;
  await signIn(start);
  await page.getByText(/API operations only/).waitFor();
  assert.equal(await page.locator("table").count(), 0);
  assert.ok(!paths.some((p) => p.endsWith("/metadata")));
  assert.deepEqual(errors, []);
  console.log("PASS API-only role has no data view or metadata fetch");
  await button("Sign out").click();
  const manager = await key("admin");
  await page.locator("#api-key").fill(manager.key);
  await button("Sign in").click();
  await button("New role").click();
  await page.locator("input[name=role]").fill("new-team");
  await page.locator("input[name=queues]").fill("billing");
  await page.locator("input[name=types]").fill("Invoice");
  await page.locator("input[value=metadata]").check();
  await button("Save role").click();
  await page.getByText("custom:new-team", { exact: true }).first().waitFor();
  await page.getByLabel("Filter activity").selectOption("role.create");
  const event = page
    .locator("details")
    .filter({ hasText: "custom:new-team" })
    .first();
  await event.locator("summary").click();
  assert.ok((await event.innerText()).includes(manager.id));
  assert.ok(!(await page.locator("body").innerText()).includes(manager.key));
  assert.deepEqual(errors, []);
  console.log(
    "PASS admin role creation, audit filter, actor and secret redaction",
  );
} finally {
  await browser.close();
  for (const queue of ["orders", "returns"]) {
    await change("/workflows/hidden-" + queue + "/terminate", { reason: "UI test finished" });
  }
}
