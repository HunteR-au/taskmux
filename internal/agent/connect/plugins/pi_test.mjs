// Runs the extension against a stand-in for pi. Started by TestPiPlugin,
// which passes the extension's path and the data folder.
import fs from "node:fs"
import path from "node:path"
import { pathToFileURL } from "node:url"

const [, , file, data] = process.argv
const dir = path.join(data, "sessions")
const show = () => {
  const files = fs.existsSync(dir) ? fs.readdirSync(dir).filter((f) => f.endsWith(".json")) : []
  if (!files.length) return "none"
  const r = JSON.parse(fs.readFileSync(path.join(dir, files[0]), "utf8"))
  return [files.length, r.session_id || "-", r.state, r.reason || "-", r.name || "-", r.cwd].join("|")
}
const expect = async (label, want) => {
  let got
  for (let i = 0; i < 80; i++) {
    got = show()
    if (got === want) return console.log("ok", label)
    await new Promise((r) => setTimeout(r, 50))
  }
  console.log(`FAIL ${label}: got ${got}, want ${want}`)
}

let idle = true
let name
// pi loads the extension again for every session.
const load = async (id, mode = "tui") => {
  const on = {}
  const plugin = (await import(pathToFileURL(file).href + "?" + id + mode)).default
  plugin({ on: (t, f) => (on[t] = f), getSessionName: () => name })
  on.session_start({}, { mode, hasUI: true, cwd: "C:\\a", isIdle: () => idle, sessionManager: { getSessionId: () => id } })
  return on
}

const hidden = await load("x", "rpc")
hidden.agent_start()
await new Promise((r) => setTimeout(r, 400))
await expect("not in a window", "none")
let on = await load("one")
await expect("open", "1|one|idle|-|-|C:\\a")
idle = false
on.agent_start()
await expect("working", "1|one|working|-|-|C:\\a")
on.ui_prompt_start()
await expect("a dialog", "1|one|waiting|question|-|C:\\a")
on.ui_prompt_end()
await expect("answered", "1|one|working|-|-|C:\\a")
idle = true
name = "Fix it"
await expect("done, and named", "1|one|idle|-|Fix it|C:\\a")
on.session_shutdown({ reason: "new" })
await expect("between sessions", "1|one|idle|-|Fix it|C:\\a")
on = await load("two")
await expect("next session", "1|two|idle|-|Fix it|C:\\a")
on.session_shutdown({ reason: "quit" })
await expect("closed", "none")
