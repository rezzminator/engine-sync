// Adds the path-scoped rules for the files a tool call names to that call's
// output. It never blocks or fails a call: an error is logged and the output
// stays as it is.
import { spawn } from "node:child_process"

const COMMAND = ["COMMAND"]
const VERSION = "DIGEST"
const TIMEOUT_MS = 10000
const TOOLS = new Set(["bash", "read", "write", "edit", "multiedit", "patch", "apply_patch", "grep"])

// run hands one payload to the command and resolves its stdout; it rejects
// with the reason when the command cannot run.
function run(payload) {
  return new Promise((resolve, reject) => {
    const child = spawn(COMMAND[0], [...COMMAND.slice(1), VERSION], { stdio: ["pipe", "pipe", "pipe"], timeout: TIMEOUT_MS })
    let stdout = ""
    let stderr = ""
    child.stdout.setEncoding("utf8").on("data", (chunk) => { stdout += chunk })
    child.stderr.setEncoding("utf8").on("data", (chunk) => { stderr += chunk })
    child.on("error", reject)
    child.on("close", (status, signal) => {
      if (status === 0) resolve(stdout)
      else reject(new Error(`exit ${status ?? signal}: ${stderr.trim()}`))
    })
    child.stdin.on("error", () => {}) // a command that never read its input is judged by its exit
    child.stdin.end(JSON.stringify(payload))
  })
}

export const EngineSyncRules = async ({ client, directory } = {}) => {
  const agents = new Map()
  const warn = async (message) => {
    try {
      await client?.app?.log?.({ body: { service: "engine-sync-rules", level: "warn", message } })
    } catch {} // the log itself is down: nothing left to tell
  }
  // agentOf names a session's agent: none for the main chat, a type for a
  // sub-agent, whose session has a parent.
  const agentOf = async (sessionID) => {
    if (!agents.has(sessionID)) {
      try {
        const info = (await client.session.get({ path: { id: sessionID } }))?.data
        if (!info) return { agent_id: sessionID }
        agents.set(sessionID, info.parentID ? { agent_id: sessionID, agent_type: info.agent } : {})
      } catch (error) {
        await warn(`session ${sessionID}: ${error}`)
        return { agent_id: sessionID }
      }
    }
    return agents.get(sessionID)
  }
  return {
    event: async ({ event }) => {
      try {
        if (event?.type === "session.created" && event.properties?.info) {
          const { id, parentID, agent } = event.properties.info
          agents.set(id, parentID ? { agent_id: id, agent_type: agent } : {})
        }
        if (event?.type === "session.compacted") {
          const session_id = event.properties.sessionID
          await run({ hook_event_name: "PostCompact", session_id, ...(await agentOf(session_id)) })
        }
      } catch (error) {
        await warn(`path-scoped rules after a compaction: ${error}`)
      }
    },
    "tool.execute.after": async (input, output) => {
      try {
        if (!TOOLS.has(input?.tool) || typeof output?.output !== "string") return
        const stdout = await run({
          hook_event_name: "PreToolUse",
          session_id: input.sessionID,
          ...(await agentOf(input.sessionID)),
          cwd: directory,
          session_root: directory,
          tool_name: input.tool,
          tool_use_id: input.callID,
          tool_input: input.args,
        })
        if (!stdout.trim()) return
        const text = JSON.parse(stdout).hookSpecificOutput?.additionalContext
        if (text) output.output += `\n\n<system-reminder>\n${text}</system-reminder>`
      } catch (error) {
        await warn(`path-scoped rules for ${input?.tool}: ${error}`)
      }
    },
  }
}
