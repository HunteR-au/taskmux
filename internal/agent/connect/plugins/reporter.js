import { spawn, spawnSync } from "node:child_process"

const TASKMUX = "__TASKMUX_EXE__"
const POLL_MS = 300

// Sends the newest state, one report at a time, so that they cannot arrive
// out of order.
function reporter(agent) {
  let last = ""
  let next
  let busy = false
  const pump = () => {
    if (busy || !next) return
    const body = next
    next = undefined
    busy = true
    let finished = false
    let limit
    const done = (failed) => {
      if (finished) return
      finished = true
      busy = false
      clearTimeout(limit)
      if (failed) setTimeout(() => (last = ""), 5000).unref?.() // try again later
      pump()
    }
    try {
      const child = spawn(TASKMUX, ["report"], { stdio: ["pipe", "ignore", "ignore"], windowsHide: true })
      // One that hangs must not hold up every report after it.
      limit = setTimeout(() => {
        try {
          child.kill()
        } catch {}
        done(true)
      }, 5000)
      limit.unref?.()
      child.on("error", () => done(true))
      child.on("close", () => done(false))
      child.stdin.on("error", () => {})
      child.stdin.end(body)
    } catch {
      done(true)
    }
  }
  return {
    send(state) {
      const body = JSON.stringify({ agent, pid: process.pid, ...state })
      if (body === last) return
      last = next = body
      pump()
    },
    end() {
      next = undefined
      const body = JSON.stringify({ agent, pid: process.pid, state: "ended" })
      try {
        spawnSync(TASKMUX, ["report"], { input: body, stdio: ["pipe", "ignore", "ignore"], windowsHide: true, timeout: 2000 })
      } catch {}
    },
  }
}

// Sends what read returns, now and whenever it changes.
function watch(out, read) {
  const check = () => {
    try {
      const state = read()
      if (state) out.send(state)
    } catch {} // never disturb the agent
  }
  check()
  const timer = setInterval(check, POLL_MS)
  timer.unref?.()
  return { check, stop: () => clearInterval(timer) }
}
