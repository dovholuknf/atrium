// atrium's hooks for pi, as a pi extension.
//
// Measured against pi 1.6.0 by reading docs/extensions.md in its package. The events map onto the same atrium
// subcommands Claude Code's hooks run, so the board cannot tell the difference:
//
//   session_start      atrium session --event start    (session id from the session manager, for resume)
//   session_shutdown   atrium session --event end
//   agent_start        atrium hook --event prompt      (a turn began, however it was started)
//   tool_call          atrium hook --event tool-start, then --event permission (awaited: the gate)
//   tool_execution_end atrium hook --event tool-end
//   ui_prompt_start    atrium hook --event notification (a dialog waits for the human)
//   agent_settled      atrium turn --event end
//
// pi asks nobody before running a tool, so the gate is the only permission ask there is. A tool_call handler that
// returns {block, reason} is how a call is refused.
//
// A HOOK MUST NEVER FAIL A SESSION. Every call swallows its own errors. Activity has one second and is not waited on.
// The gate is waited on and fails OPEN: anything but an explicit deny lets the tool run.
//
// Only a session atrium launched is reported: without ATRIUM_RUNNER this extension does nothing.

import { spawn, spawnSync } from "node:child_process"
import { readFileSync } from "node:fs"
import { homedir } from "node:os"
import { join } from "node:path"

const RUNNER = "pi"
const ACTIVITY_MS = 1000
const SESSION_MS = 3000
const TURN_MS = 2000

const TOOL_NAMES = { bash: "Bash", edit: "Edit", write: "Write", read: "Read", ls: "Read", find: "Glob", grep: "Grep" }
const ARG_NAMES = { path: "file_path" }
const PI_ARGS = Object.fromEntries(Object.entries(ARG_NAMES).map(([k, v]) => [v, k]))

const claudeTool = (tool) => TOOL_NAMES[String(tool || "").toLowerCase()] || String(tool || "")

function claudeArgs(args) {
  if (!args || typeof args !== "object") return {}
  const out = {}
  for (const [k, v] of Object.entries(args)) out[ARG_NAMES[k] || k] = v
  return out
}

const isObject = (v) => v !== null && typeof v === "object" && !Array.isArray(v)

// applyEdit makes `args` say what the human approved, IN PLACE: pi runs the tool on the object it handed the handler.
// False when it cannot be applied, and the caller refuses the call rather than run what nobody approved.
function applyEdit(upd, args) {
  if (!isObject(upd) || !isObject(args)) return false
  try {
    const want = {}
    for (const [k, v] of Object.entries(upd)) want[PI_ARGS[k] || k] = v
    for (const k of Object.keys(args)) if (!(k in want)) delete args[k]
    Object.assign(args, want)
    return Object.entries(want).every(([k, v]) => args[k] === v)
  } catch {
    return false
  }
}

function locationFile() {
  const env = process.env
  if (process.platform === "win32") {
    return join(env.LOCALAPPDATA || join(homedir(), "AppData", "Local"), "atrium", "daemon.json")
  }
  if (process.platform === "darwin") return join(homedir(), "Library", "Caches", "atrium", "daemon.json")
  if (env.XDG_RUNTIME_DIR) return join(env.XDG_RUNTIME_DIR, "atrium", "daemon.json")
  if (env.XDG_STATE_HOME) return join(env.XDG_STATE_HOME, "atrium", "daemon.json")
  return join(homedir(), ".local", "state", "atrium", "daemon.json")
}

// atriumExe is resolved per call: the daemon can be redeployed to a new path while this session is open.
function atriumExe() {
  const override = (process.env.ATRIUM_HOOK_EXE || "").trim()
  if (override) return override
  try {
    const exe = String(JSON.parse(readFileSync(locationFile(), "utf8")).exe || "").trim()
    if (exe) return exe
  } catch {}
  return "atrium"
}

// run starts one atrium subcommand with a payload on stdin and resolves with what it printed, or "". Never rejects.
function run(args, payload, timeoutMs, cwd) {
  return new Promise((resolve) => {
    let out = ""
    let done = false
    const finish = () => {
      if (done) return
      done = true
      clearTimeout(timer)
      resolve(out)
    }
    let child
    try {
      child = spawn(atriumExe(), args, { cwd, windowsHide: true, stdio: ["pipe", "pipe", "ignore"] })
    } catch {
      return resolve("")
    }
    const timer = timeoutMs > 0 ? setTimeout(() => {
      try { child.kill() } catch {}
      finish()
    }, timeoutMs) : undefined
    child.on("error", finish)
    child.on("close", finish)
    child.stdout?.on("data", (b) => { out += b.toString() })
    try {
      child.stdin.on("error", () => {})
      child.stdin.end(JSON.stringify(payload || {}))
    } catch {}
  })
}

export default function (pi) {
  if (!(process.env.ATRIUM_RUNNER || "").trim()) return

  let cwd = process.cwd()
  let sessionID = ""
  const base = (extra) => ({ cwd, session_id: sessionID, ...extra })
  const activity = (event, payload) => {
    run(["hook", "--event", event, "--runner", RUNNER], base(payload), ACTIVITY_MS, cwd)
  }

  let ended = false
  const sessionEnd = (reason) => {
    if (ended) return
    ended = true
    try {
      spawnSync(atriumExe(), ["session", "--event", "end", "--runner", RUNNER], {
        cwd, windowsHide: true, timeout: SESSION_MS, stdio: ["pipe", "ignore", "ignore"],
        input: JSON.stringify(base({ reason: reason || "exit" })),
      })
    } catch {}
  }
  process.once("exit", () => sessionEnd("exit"))

  pi.on("session_start", async (event, ctx) => {
    try {
      cwd = ctx.cwd || cwd
      sessionID = ctx.sessionManager.getSessionId() || ""
      ended = false
      const source = event?.reason === "resume" || event?.reason === "fork" ? "resume" : "startup"
      run(["session", "--event", "start", "--runner", RUNNER], base({ source }), SESSION_MS, cwd)
    } catch {}
  })

  pi.on("session_shutdown", async (event) => {
    try {
      // A replaced session starts the next one at once, so only a real exit ends the card.
      if (event?.reason === "quit") sessionEnd("exit")
    } catch {}
  })

  pi.on("agent_start", async () => {
    try { activity("prompt", {}) } catch {}
  })

  pi.on("ui_prompt_start", async () => {
    try { activity("notification", { notification_type: "agent_needs_input" }) } catch {}
  })

  pi.on("tool_execution_end", async (event) => {
    try { activity("tool-end", { tool_name: claudeTool(event?.toolName), tool_use_id: event?.toolCallId || "" }) } catch {}
  })

  pi.on("tool_call", async (event) => {
    let ans
    try {
      const payload = base({
        tool_name: claudeTool(event.toolName), tool_input: claudeArgs(event.input), tool_use_id: event.toolCallId || "",
      })
      activity("tool-start", payload)
      // No deadline: a human may take minutes. atrium prints nothing when it is down, which lets the tool through.
      const out = await run(["hook", "--event", "permission", "--runner", RUNNER], payload, 0, cwd)
      ans = JSON.parse(out || "null")?.hookSpecificOutput
    } catch {
      return
    }
    if (!ans) return
    if (ans.permissionDecision === "deny") {
      return { block: true, reason: "atrium denied this tool call: " + (ans.permissionDecisionReason || "blocked via atrium") }
    }
    if (ans.permissionDecision === "allow" && ans.updatedInput !== undefined && !applyEdit(ans.updatedInput, event.input)) {
      return { block: true, reason: "atrium approved an edited version of this tool call that could not be applied, so nothing was run" }
    }
  })

  // A queued message for an idle card comes back from `atrium turn` as a block, and the reason is the message.
  // pi has no Stop hook to return it to, so it is sent as the next user message.
  pi.on("agent_settled", async () => {
    try {
      const out = await run(["turn", "--event", "end", "--runner", RUNNER], base({ hook_event_name: "Stop" }), TURN_MS, cwd)
      let ans
      try { ans = JSON.parse(out) } catch {}
      if (ans?.decision === "block" && typeof ans.reason === "string" && ans.reason.trim()) {
        pi.sendUserMessage(ans.reason)
      }
    } catch {}
  })
}
