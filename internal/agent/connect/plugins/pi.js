// Written by `taskmux setup pi`. Remove with `taskmux setup --remove pi`.
//
// Tells taskmux whether pi is working, idle or waiting for you. It only reads
// pi's state: it never answers a prompt, and sends no prompts, commands or
// output.
//@reporter

export default function (pi) {
  let ctx
  let watching
  let asking = false

  const read = () => {
    if (!ctx) return
    return {
      session_id: ctx.sessionManager.getSessionId() ?? "",
      state: asking ? "waiting" : ctx.isIdle() ? "idle" : "working",
      reason: asking ? "question" : "",
      name: pi.getSessionName() ?? "",
      model: ctx.model?.id ?? "",
      cwd: ctx.cwd ?? "",
    }
  }

  pi.on("session_start", (_event, c) => {
    // Without a window it is part of another program, or of another pi.
    if (c.mode ? c.mode !== "tui" : !c.hasUI) return
    ctx = c
    // pi loads this file again for every session, but there is one reporter,
    // so that an old session's last report cannot overtake the new one's.
    globalThis.taskmuxReporter ??= reporter("pi")
    watching?.stop()
    watching = watch(globalThis.taskmuxReporter, read)
  })
  pi.on("agent_start", () => watching?.check())

  // Dialogs of other extensions. Version 0.80.3 does not have these events yet.
  pi.on("ui_prompt_start", () => {
    asking = true
    watching?.check()
  })
  pi.on("ui_prompt_end", () => {
    asking = false
    watching?.check()
  })

  pi.on("session_shutdown", (event) => {
    if (!watching) return
    watching.stop()
    watching = ctx = undefined
    if (!event.reason || event.reason === "quit") globalThis.taskmuxReporter.end()
  })
}
