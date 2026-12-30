// Runs the plugin against stand-ins for OpenCode 1 and 2. Started by
// TestOpencodePlugin, which passes the plugin's path and the data folder.
import fs from "node:fs"
import path from "node:path"
import { pathToFileURL } from "node:url"

const [, , file, data] = process.argv
const plugin = (await import(pathToFileURL(file).href)).default
const dir = path.join(data, "sessions")
const show = () => {
  const files = fs.existsSync(dir) ? fs.readdirSync(dir).filter((f) => f.endsWith(".json")) : []
  if (!files.length) return "none"
  const r = JSON.parse(fs.readFileSync(path.join(dir, files[0]), "utf8"))
  return [files.length, r.session_id || "-", r.state, r.reason || "-", r.name || "-", r.cwd].join("|")
}
// Wait for the expected line rather than a fixed time.
const expect = async (label, want) => {
  let got
  for (let i = 0; i < 80; i++) {
    got = show()
    if (got === want) return console.log("ok", label)
    await new Promise((r) => setTimeout(r, 50))
  }
  console.log(`FAIL ${label}: got ${got}, want ${want}`)
}

{
  const s = { a: { title: "Fix it", directory: "C:\\a" }, kid: { parentID: "a" }, z: { title: "Other" }, zkid: { parentID: "z" } }
  const status = {}, perm = {}, quest = {}, on = {}
  let dispose
  const api = {
    state: {
      ready: false, path: { directory: "C:\\home" },
      session: { get: (i) => s[i], status: (i) => status[i], permission: (i) => perm[i] ?? [], question: (i) => quest[i] ?? [] },
    },
    route: { current: { name: "home" } },
    event: { on: (t, f) => ((on[t] = f), () => delete on[t]) },
    lifecycle: { onDispose: (f) => (dispose = f) },
  }
  await plugin.tui(api)
  await new Promise((r) => setTimeout(r, 400))
  await expect("v1 not ready", "none")
  api.state.ready = true
  await expect("v1 home", "1|-|idle|-|-|C:\\home")
  api.route.current = { name: "session", params: { sessionID: "a" } }
  await expect("v1 open", "1|a|idle|-|Fix it|C:\\a")
  status.a = { type: "busy" }
  await expect("v1 busy", "1|a|working|-|Fix it|C:\\a")
  perm.a = [{}]
  await expect("v1 permission", "1|a|waiting|permission prompt|Fix it|C:\\a")
  perm.a = []
  quest.kid = [{}]
  on["question.asked"]({ properties: { sessionID: "kid" } })
  await expect("v1 subagent question", "1|a|waiting|question|Fix it|C:\\a")
  quest.kid = []
  perm.zkid = [{}]
  on["permission.asked"]({ properties: { sessionID: "zkid" } })
  await expect("v1 other session's prompt is not ours", "1|a|working|-|Fix it|C:\\a")
  status.a = { type: "retry" }
  api.route.current = { name: "session", params: { sessionID: "kid" } }
  await expect("v1 viewing a subagent", "1|a|working|-|Fix it|C:\\a")
  status.a = { type: "idle" }
  await expect("v1 idle", "1|a|idle|-|Fix it|C:\\a")
  dispose()
  await expect("v1 closed", "none")
  console.log(Object.keys(on).length === 0 ? "ok v1 unsubscribed" : "FAIL v1 unsubscribed")
}
{
  const s = { b: { title: "Two", location: { directory: "C:\\b" } } }
  const status = {}, perm = {}, form = {}
  let route = { type: "home" }
  const stop = plugin.setup({
    location: undefined,
    ui: { router: { current: () => route } },
    data: {
      location: { default: () => ({ directory: "C:\\home" }) },
      session: {
        get: (i) => s[i], root: () => "b", family: () => ["b", "kid"], status: (i) => status[i] ?? "idle",
        permission: { list: (i) => perm[i] }, form: { list: (i) => form[i] },
      },
    },
  })
  await expect("v2 home", "1|-|idle|-|-|C:\\home")
  route = { type: "session", sessionID: "b" }
  status.kid = "running"
  await expect("v2 subagent running", "1|b|working|-|Two|C:\\b")
  form.b = [{}]
  await expect("v2 question", "1|b|waiting|question|Two|C:\\b")
  perm.kid = [{}]
  await expect("v2 permission", "1|b|waiting|permission prompt|Two|C:\\b")
  form.b = perm.kid = []
  status.kid = "idle"
  await expect("v2 idle", "1|b|idle|-|Two|C:\\b")
  stop()
  await expect("v2 closed", "none")
}
