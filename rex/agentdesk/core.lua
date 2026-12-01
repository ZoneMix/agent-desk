-- agentdesk core: find the Claude Code and Grok agents running in Rex panes,
-- read their state from the registry that agentdesk-hook writes, and type a
-- message into one of them. Shared by the init.lua actions and the CLI.

local M = {}

local HOME = os.getenv("HOME") or ""
M.STATE_DIR = HOME .. "/.local/state/agentdesk"
M.AGENTS_DIR = M.STATE_DIR .. "/agents"
M.REPLIES_DIR = M.STATE_DIR .. "/replies"
M.FRONT_DESK_DIR = HOME .. "/.config/agentdesk/frontdesk"
M.FRONT_DESK_LABEL = "Front Desk"

local SHELL_FLAVOR = "com.superlogical.terminal.shell"
local MIN_SUFFIX = 4
local PASTE_START, PASTE_END, ENTER = "\27[200~", "\27[201~", "\r"
-- A message may only go to an agent waiting at its prompt.
local SENDABLE = { idle = true, done = true }
local STATE_ORDER = { blocked = 1, done = 2, idle = 3, working = 4 }

local function read_file(path)
  local f = io.open(path, "r")
  if not f then return nil end
  local text = f:read("*a")
  f:close()
  return text
end

local function decode_file(path)
  local text = read_file(path)
  if not text or text == "" then return nil end
  local ok, value = pcall(rex.json.decode, text)
  if ok and type(value) == "table" then return value end
  return nil
end

local function registry_files()
  local r, err = rex.exec({ "/bin/ls", "-1", M.AGENTS_DIR })
  if r == nil then return nil, "cannot list " .. M.AGENTS_DIR .. ": " .. tostring(err) end
  -- A missing directory only means no agent has reported yet.
  if not r.ok then return {} end
  local names = {}
  for name in r.stdout:gmatch("[^\n]+") do
    if name:match("^[0-9a-f-]+%.json$") then names[#names + 1] = name end
  end
  return names
end

-- Session methods only answer for sessions this connection is attached to.
-- Each action or script run can be a different connection, so attach every
-- time rather than remembering it.
local function attach_all()
  local ok, err = rex.call("session.attach_all", { event_scope = "session" })
  if not ok then return nil, "session.attach_all failed: " .. tostring(err) end
  return true
end

-- Map every block on the server to the session that holds it. complete is
-- false when some session could not be listed.
local function block_locations()
  local ok, aerr = attach_all()
  if not ok then return nil, aerr end
  local list, err = rex.call("session.list")
  if not list then return nil, "session.list failed: " .. tostring(err) end
  local where, complete = {}, true
  for _, s in ipairs(list.sessions or {}) do
    local blocks = rex.call("session.list_blocks", { session_id = s.session_id })
    if not blocks then complete = false end
    for _, b in ipairs((blocks or {}).blocks or {}) do
      where[b.block_id] = { session_id = s.session_id, session_label = s.label }
    end
  end
  return where, nil, complete
end

-- Whether the agent recorded in entry is still the program in its pane:
-- true, false, or nil when Rex could not say.
local function still_running(entry, loc)
  local p = rex.call("block.method", {
    session_id = loc.session_id, block_id = entry.block_id, method = "process",
  })
  if not p then return nil end
  local fg = p.foreground and p.foreground.pid
  local child = p.child and p.child.pid
  return fg == entry.pid or child == entry.pid
end

local function with_location(entry, loc)
  local out = {}
  for k, v in pairs(entry) do out[k] = v end
  -- The registry's session_id is the agent's own; Rex's session replaces it.
  out.agent_session_id = entry.session_id
  out.session_id = loc.session_id
  out.session_label = loc.session_label
  out.target = entry.agent .. ":" .. entry.project
  out.front_desk = entry.cwd == M.FRONT_DESK_DIR
  return out
end

local function by_state(a, b)
  local sa, sb = STATE_ORDER[a.state] or 9, STATE_ORDER[b.state] or 9
  if sa ~= sb then return sa < sb end
  return a.target < b.target
end

-- Every live agent, waiting-on-you first. Stale registry entries (pane
-- closed, or the agent exited without SessionEnd) are removed.
-- opts.exclude_block leaves out the caller's own pane.
function M.agents(opts)
  opts = opts or {}
  local files, err = registry_files()
  if not files then return nil, err end
  local where, werr, complete = block_locations()
  if not where then return nil, werr end
  local live = {}
  for _, name in ipairs(files) do
    local path = M.AGENTS_DIR .. "/" .. name
    local entry = decode_file(path)
    local loc = entry and where[entry.block_id]
    if entry and loc then
      if entry.block_id ~= opts.exclude_block then
        local item = with_location(entry, loc)
        -- false when another program has the pane's foreground (an editor,
        -- a tool, or a shell after the agent exited): never type into it.
        item.in_pane = still_running(entry, loc) == true
        live[#live + 1] = item
      end
    elseif entry and complete then
      -- The pane is gone, so the entry is stale.
      os.remove(path)
    end
  end
  table.sort(live, by_state)
  return live
end

local function matches(entry, target)
  local t = target:lower()
  if entry.block_id == target then return true end
  if #t >= MIN_SUFFIX and entry.block_id:sub(-#t) == t then return true end
  return entry.target:lower() == t or entry.project:lower() == t
end

-- Find exactly one agent by "agent:project", project, or block ID (or its end).
function M.resolve(list, target)
  if type(target) ~= "string" or target == "" then return nil, "no target given" end
  local found = {}
  for _, e in ipairs(list) do
    if matches(e, target) then found[#found + 1] = e end
  end
  if #found == 1 then return found[1] end
  if #found == 0 then return nil, "no running agent matches " .. target end
  local names = {}
  for _, e in ipairs(found) do names[#names + 1] = e.target .. " (" .. e.block_id:sub(-6) .. ")" end
  return nil, target .. " is ambiguous: " .. table.concat(names, ", ")
end

-- Drop control characters so a message cannot end the paste early or send
-- terminal sequences. Newlines and tabs stay.
local function clean(text)
  return (text:gsub("[%z\1-\8\11-\31\127]", ""))
end

local function write(entry, data)
  return rex.call("block.method", {
    session_id = entry.session_id, block_id = entry.block_id,
    method = "write", args = { data = data },
  })
end

-- Type text into the agent's prompt as a bracketed paste, then Enter.
-- pause, when given, is called between the paste and Enter.
function M.send(entry, text, pause)
  if not entry.in_pane then
    return nil, entry.target .. " is not the program in its pane right now; nothing was sent"
  end
  if not SENDABLE[entry.state] then
    return nil, entry.target .. " is " .. tostring(entry.state) .. ", not at its prompt; nothing was sent"
  end
  local body = clean(text or "")
  if body:match("^%s*$") then return nil, "empty message; nothing was sent" end
  local ok, err = write(entry, PASTE_START .. body .. PASTE_END)
  if not ok then return nil, "write failed: " .. tostring(err) end
  if pause then pause() end
  ok, err = write(entry, ENTER)
  if not ok then return nil, "Enter failed: " .. tostring(err) end
  return { target = entry.target, block_id = entry.block_id, sent_at = os.date("!%Y-%m-%dT%H:%M:%SZ") }
end

-- Keys a person can press through Agent Desk, and the states each is
-- allowed in. shift+tab cycles Claude Code's permission mode at its prompt;
-- escape interrupts a turn or cancels a prompt; the rest answer a prompt.
local KEYS = { ["shift+tab"] = "\27[Z", escape = "\27", enter = "\r", up = "\27[A", down = "\27[B" }
local AT_PROMPT = { idle = true, done = true }
local ANSWERING = { blocked = true, working = true }
local KEY_STATES = { ["shift+tab"] = AT_PROMPT, escape = ANSWERING, enter = ANSWERING, up = ANSWERING, down = ANSWERING }
for d = 1, 9 do
  KEYS[tostring(d)] = tostring(d)
  KEY_STATES[tostring(d)] = ANSWERING
end

function M.key(entry, name)
  local bytes, states = KEYS[name], KEY_STATES[name]
  if not bytes then return nil, "key not allowed: " .. tostring(name) end
  if not entry.in_pane then return nil, entry.target .. " is not the program in its pane right now" end
  if not states[entry.state] then
    return nil, name .. " is not allowed while " .. entry.target .. " is " .. tostring(entry.state)
  end
  local ok, err = write(entry, bytes)
  if not ok then return nil, "write failed: " .. tostring(err) end
  return { target = entry.target, key = name }
end

-- Stop an agent by closing its pane. When it is the session's only pane,
-- the whole session closes, so no empty session is left behind.
function M.stop(entry)
  local ok, err = attach_all()
  if not ok then return nil, err end
  local blocks = (rex.call("session.list_blocks", { session_id = entry.session_id }) or {}).blocks or {}
  if #blocks == 1 and blocks[1].block_id == entry.block_id then
    ok, err = rex.call("session.destroy", { session_id = entry.session_id })
  else
    ok, err = rex.call("block.close", { session_id = entry.session_id, block_id = entry.block_id })
  end
  if not ok then return nil, "closing the pane failed: " .. tostring(err) end
  return { stopped = entry.target }
end

function M.reply(entry)
  local uuid = entry.block_id:gsub("^block:", "")
  local text = read_file(M.REPLIES_DIR .. "/" .. uuid .. ".md")
  return { target = entry.target, state = entry.state, reply_at = entry.reply_at, reply = text }
end

-- Focus the agent's pane on the server, then ask the app to show its
-- session. From a script the app only listens with Remote Control on, so
-- shown is false there without it.
function M.focus(entry)
  local ok, err = rex.call("session.focus_block", { session_id = entry.session_id, block_id = entry.block_id })
  if not ok then return nil, "focus failed: " .. tostring(err) end
  local called, queued, qerr = pcall(rex.client.queue, "session.select", { session_id = entry.session_id })
  local shown = called and queued ~= nil and qerr == nil
  return { focused = entry.target, shown = shown, show_error = (not shown) and tostring(qerr or queued) or nil }
end

local function find_session(label)
  local list = rex.call("session.list") or {}
  for _, s in ipairs(list.sessions or {}) do
    if (s.label or ""):lower() == label:lower() then return s.session_id end
  end
  return nil
end

-- Run command (a list) in dir, in a new tab labeled window_label of the
-- session labeled label (created when missing).
function M.open_command(label, window_label, dir, command)
  local ok, err = attach_all()
  if not ok then return nil, err end
  local layout = rex.layout.block{
    flavor = SHELL_FLAVOR,
    options = { cwd = dir, command = command },
  }
  local sid = find_session(label)
  if sid then
    return rex.call("session.new_window", { session_id = sid, window_label = window_label, layout = layout })
  end
  return rex.call("session.create", {
    label = label,
    initial_windows = { { window_label = window_label, layout = layout } },
  })
end

-- Start an agent in dir, in a new tab of the session labeled label.
-- agent is "claude", "grok" or "agy" (Antigravity); extra is a list of arguments the caller has
-- already validated.
-- Claude sessions write summaries of their thinking into the transcript,
-- so Agent Desk can show them. Per session only; the user's settings are
-- untouched.
local CLAUDE_SETTINGS = '{"showThinkingSummaries":true}'
-- Antigravity (agy) starts on Gemini 4 Neon at XHigh effort.
local AGY_MODEL = "gemini-4-neon-xhigh"

function M.open(dir, agent, label, extra)
  local command = { agent }
  if agent == "claude" then
    command[#command + 1] = "--settings"
    command[#command + 1] = CLAUDE_SETTINGS
  elseif agent == "agy" then
    command[#command + 1] = "--model"
    command[#command + 1] = AGY_MODEL
  end
  for _, a in ipairs(extra or {}) do command[#command + 1] = a end
  return M.open_command(label, agent, dir, command)
end

-- The session and window IDs of the tab labeled window_label in the session
-- labeled label, or nil.
function M.find_window(label, window_label)
  local ok = attach_all()
  local sid = ok and find_session(label)
  if not sid then return nil end
  local view = rex.call("session.view", { session_id = sid }) or {}
  for _, w in ipairs(view.windows or {}) do
    if w.label == window_label then return sid, w.window_id end
  end
  return sid, nil
end

-- Whether the focused pane of a tab is running a program whose name (or
-- argv[0], which Node programs set through process.title) starts with name.
function M.window_runs(session_id, window_id, name)
  local view = rex.call("session.view", { session_id = session_id }) or {}
  for _, w in ipairs(view.windows or {}) do
    if w.window_id == window_id and w.focused_block_id then
      local p = rex.call("block.method", { session_id = session_id, block_id = w.focused_block_id, method = "process" })
      local fg = p and p.foreground or {}
      local argv0, pname = fg.argv0 or "", fg.name or ""
      return argv0:sub(1, #name) == name or pname:sub(1, #name) == name
    end
  end
  return false
end

-- Make a tab active on the server and ask the app to show it.
function M.show_window(session_id, window_id)
  rex.call("session.focus_window", { session_id = session_id, window_id = window_id })
  local called, queued, qerr = pcall(rex.client.queue, "session.select", { session_id = session_id, window_id = window_id })
  return called and queued ~= nil and qerr == nil
end

return M
