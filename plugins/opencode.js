// Written by `taskmux setup opencode`. Remove with `taskmux setup --remove opencode`.
//
// Tells taskmux whether the session open in this window is working, idle or
// waiting for you. It only reads OpenCode's state: it never answers a prompt,
// and sends no prompts, commands or output. It has no imports from OpenCode,
// so that one file works with version 1 (`tui`) and version 2 (`setup`).
//@reporter

function follow(read) {
  const out = reporter("opencode")
  const { stop } = watch(out, read)
  return () => {
    stop()
    out.end()
  }
}

function describe(info, id, folder, working, permission, question, model = info?.model?.id) {
  const waiting = permission || question
  return {
    session_id: id ?? "",
    state: waiting ? "waiting" : working ? "working" : "idle",
    reason: permission ? "permission prompt" : question ? "question" : "",
    name: info?.title ?? "",
    model: model ?? "",
    cwd: folder ?? "",
  }
}

// Version 1. Subagent sessions are not listed anywhere, so remember each one
// that asks something, and count it as its parent asking.
async function tui(api) {
  const asked = new Set()
  const session = api.state.session
  const rootOf = (id) => {
    for (let i = 0; i < 20; i++) {
      const parent = session.get(id)?.parentID
      if (!parent) break
      id = parent
    }
    return id
  }
  const remember = (event) => asked.add(event.properties.sessionID)
  const stops = [api.event.on("permission.asked", remember), api.event.on("question.asked", remember)]

  const stop = follow(() => {
    if (!api.state.ready) return
    const route = api.route.current
    // A dialog or another plugin's page: keep what was reported last.
    if (route.name !== "home" && route.name !== "session") return
    if (route.name === "home") return describe(undefined, "", api.state.path.directory, false, false, false)
    const id = rootOf(route.params.sessionID)
    let permission = false
    let question = false
    for (const sid of new Set([id, route.params.sessionID, ...asked])) {
      if (rootOf(sid) !== id) continue
      const p = session.permission(sid).length > 0
      const q = session.question(sid).length > 0
      if (!p && !q) asked.delete(sid)
      permission ||= p
      question ||= q
    }
    const info = session.get(id)
    const status = session.status(id)?.type ?? "idle"
    const last = session.messages?.(id)?.findLast((m) => m.role === "assistant")
    return describe(info, id, info?.directory ?? api.state.path.directory, status !== "idle", permission, question, last?.modelID)
  })
  api.lifecycle.onDispose(() => {
    stops.forEach((off) => off())
    stop()
  })
}

// Version 2.
function setup(context) {
  const session = context.data.session
  return follow(() => {
    const route = context.ui.router.current()
    const here = context.location?.directory ?? context.data.location.default()?.directory
    if (route.type === "home") return describe(undefined, "", here, false, false, false)
    if (route.type !== "session") return
    const id = session.root(route.sessionID) ?? route.sessionID
    const family = new Set([id, route.sessionID, ...(session.family(id) ?? [])])
    let permission = false
    let question = false
    let working = false
    for (const sid of family) {
      permission ||= (session.permission.list(sid) ?? []).length > 0
      question ||= (session.form.list(sid, context.location) ?? []).length > 0
      working ||= session.status(sid) === "running"
    }
    const info = session.get(id)
    return describe(info, id, info?.location?.directory ?? here, working, permission, question)
  })
}

export default { id: "taskmux", tui, setup }
