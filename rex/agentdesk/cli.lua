-- agentdesk CLI, run as: rex do cli.lua --args '{"cmd": "...", ...}'
-- The `agentdesk` shell wrapper builds the arguments. Every command returns
-- a table, which `rex do` prints as JSON; a failure raises an error.

local HOME = os.getenv("HOME") or ""
package.path = HOME .. "/.config/rex/?.lua;" .. package.path
local core = require("agentdesk.core")

local POLL_SECONDS = 2
local DEFAULT_TIMEOUT = 600
local PASTE_SETTLE_SECONDS = 0.3
local UUID_PATTERN = "^%x%x%x%x%x%x%x%x%-%x%x%x%x%-%x%x%x%x%-%x%x%x%x%-%x%x%x%x%x%x%x%x%x%x%x%x$"

local args = rex.args or {}

local function fail(msg) error(msg, 0) end

local function must(value, err)
  if value == nil then fail(err) end
  return value
end

local function others()
  return must(core.agents({ exclude_block = rex.block_id }))
end

local function find(target)
  return must(core.resolve(others(), target))
end

local function summary(e)
  return {
    target = e.target, agent = e.agent, project = e.project, cwd = e.cwd,
    state = e.state, kind = e.kind, updated_at = e.updated_at,
    reply_at = e.reply_at, session = e.session_label, block_id = e.block_id,
    session_id = e.session_id, agent_session_id = e.agent_session_id,
    transcript_path = e.transcript_path,
    in_pane = e.in_pane, front_desk = e.front_desk or nil,
  }
end

local function list()
  local out = {}
  for _, e in ipairs(others()) do out[#out + 1] = summary(e) end
  return { count = #out, agents = out }
end

local function send()
  local entry = find(args.target)
  return must(core.send(entry, args.text, function() rex.sleep(PASTE_SETTLE_SECONDS) end))
end

-- Wait until the agent's turn that started at or after `since` has ended.
local function wait_for(target, since, timeout)
  local deadline = os.time() + (timeout or DEFAULT_TIMEOUT)
  while true do
    local entry = find(target)
    local fresh = since == nil or (entry.updated_at or "") >= since
    if fresh and entry.state ~= "working" then return entry end
    if os.time() >= deadline then
      fail(entry.target .. " is still " .. tostring(entry.state) .. " after " .. (timeout or DEFAULT_TIMEOUT) .. "s")
    end
    rex.sleep(POLL_SECONDS)
  end
end

local function wait()
  return summary(wait_for(args.target, args.since, args.timeout))
end

local function read()
  return core.reply(find(args.target))
end

local function ask()
  local sent = send()
  local entry = wait_for(args.target, sent.sent_at, args.timeout)
  local out = core.reply(entry)
  if entry.state == "blocked" then
    out.reply = nil
    out.note = entry.target .. " is waiting for a permission answer in its pane"
  end
  return out
end

local function focus()
  local entry = find(args.target)
  local out = must(core.focus(entry))
  out.session = entry.session_label
  if not out.shown then
    out.note = "focused in Rex, but the app was not switched; turn on Remote Control in Rex Settings > General, or press ctrl+s then a"
  end
  return out
end

local function open()
  local dir = must(args.dir, "open needs a directory")
  local agent = args.agent or "claude"
  if agent ~= "claude" and agent ~= "grok" and agent ~= "agy" then fail("agent must be claude, grok or agy") end
  local label = args.session or dir:match("([^/]+)/*$") or dir
  local extra = {}
  if args.resume then
    -- Continue a Claude session (such as one from Claude Desktop) as a fork,
    -- so the original keeps its own history.
    if agent ~= "claude" or not tostring(args.resume):match(UUID_PATTERN) then
      fail("resume needs agent claude and a session UUID")
    end
    extra = { "--resume", args.resume, "--fork-session" }
  end
  must(core.open(dir, agent, label, extra))
  return { opened = agent, dir = dir, session = label, resumed = args.resume }
end

local function key()
  return must(core.key(find(args.target), args.key))
end

local function stop()
  return must(core.stop(find(args.target)))
end

local COMMANDS = {
  list = list, send = send, wait = wait, read = read,
  ask = ask, focus = focus, open = open, key = key, stop = stop,
}

local command = COMMANDS[args.cmd or ""]
if not command then fail("unknown command: " .. tostring(args.cmd)) end
return command()
