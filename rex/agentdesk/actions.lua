-- agentdesk actions: pick an agent, jump to the one that needs you, message
-- one, and open the Front Desk chat. Keys are bound in init.lua.

local core = require("agentdesk.core")

local FRONT_DESK_AGENT = "claude"
local STATE_ICON = { blocked = "person", done = "star", idle = "terminal", working = "clock" }
local STATE_TEXT = {
  blocked = "needs you", done = "reply ready", idle = "at its prompt", working = "working",
}
local NEEDS_YOU = { blocked = true, done = true }

local function warn(what, err)
  rex.log("warn", "agentdesk: " .. what .. ": " .. tostring(err))
end

local function item(e)
  local where = e.front_desk and "Front Desk" or (e.session_label or "")
  return {
    id = e.block_id,
    title = e.target,
    subtitle = e.cwd .. "  (" .. where .. ")",
    detail = STATE_TEXT[e.state] or tostring(e.state),
    icon = STATE_ICON[e.state] or "terminal",
  }
end

-- Ask the person to choose one agent from list; returns its entry or nil.
local function choose(title, list)
  local items, by_id = {}, {}
  for _, e in ipairs(list) do
    items[#items + 1] = item(e)
    by_id[e.block_id] = e
  end
  if #items == 0 then
    rex.ui.pick{ title = title, items = { { id = "none", title = "No agents found" } } }
    return nil
  end
  local id, why = rex.ui.pick{ title = title, placeholder = "Filter agents", items = items }
  if id == nil and why ~= "cancelled" then warn("picker", why) end
  return id and by_id[id]
end

local function live_agents()
  local list, err = core.agents()
  if not list then warn("listing agents", err) end
  return list or {}
end

local function focus(e)
  local ok, err = core.focus(e)
  if not ok then warn("focusing " .. e.target, err) end
end

rex.action{
  name = "agentdesk_agents",
  title = "Agents…",
  run = function()
    local e = choose("Agents", live_agents())
    if e then focus(e) end
  end,
}

rex.action{
  name = "agentdesk_next",
  title = "Go to Agent That Needs You",
  run = function()
    for _, e in ipairs(live_agents()) do
      if NEEDS_YOU[e.state] and e.in_pane and not e.front_desk then return focus(e) end
    end
  end,
}

rex.action{
  name = "agentdesk_message",
  title = "Message Agent…",
  run = function()
    local ready = {}
    for _, e in ipairs(live_agents()) do
      if e.in_pane and (e.state == "idle" or e.state == "done") then ready[#ready + 1] = e end
    end
    local e = choose("Message which agent?", ready)
    if not e then return end
    local text = rex.ui.input{ title = "Message " .. e.target, confirm = "Send" }
    if text == nil then return end
    local ok, err = core.send(e, text)
    if not ok then warn("sending to " .. e.target, err) end
  end,
}

local DESK_SESSION = "Agent Desk"
local DESK_WINDOW = "desk"
-- A login shell, so PATH finds node and agentdesk-tui.
local DESK_COMMAND = { "/bin/zsh", "-lc", "exec agentdesk-tui" }
local DESK_PROCESS = "agentdesk"

local GUI_WINDOW = "gui"
local GUI_COMMAND = { "/bin/zsh", "-lc", "exec agentdesk-gui" }
local GUI_PROCESS = "terminal-browser"
local APP_PATH = (os.getenv("HOME") or "") .. "/Applications/Agent Desk.app"

-- Show a tab of the "Agent Desk" session, starting it (or replacing a tab
-- whose program has exited, say after a restart) when needed.
local function open_desk_tab(window, command, process)
  local sid, wid = core.find_window(DESK_SESSION, window)
  if wid and core.window_runs(sid, wid, process) then return core.show_window(sid, wid) end
  if wid then rex.call("session.close_window", { session_id = sid, window_id = wid }) end
  local ok, err = core.open_command(DESK_SESSION, window, os.getenv("HOME"), command)
  if not ok then error("Agent Desk could not open: " .. tostring(err), 0) end
  sid, wid = core.find_window(DESK_SESSION, window)
  if wid then core.show_window(sid, wid) end
end

rex.action{
  name = "agentdesk_tui",
  title = "Agent Desk (terminal)",
  run = function() open_desk_tab(DESK_WINDOW, DESK_COMMAND, DESK_PROCESS) end,
}

rex.action{
  name = "agentdesk_gui",
  title = "Agent Desk (in a Rex tab)",
  run = function() open_desk_tab(GUI_WINDOW, GUI_COMMAND, GUI_PROCESS) end,
}

rex.action{
  name = "agentdesk_app",
  title = "Agent Desk (Mac app)",
  run = function()
    local r, err = rex.exec({ "/usr/bin/open", APP_PATH })
    if not r or not r.ok then error("Agent Desk app could not open: " .. tostring(err or (r and r.stderr)), 0) end
  end,
}

local HOME = os.getenv("HOME") or ""
local AGENT_ITEMS = {
  { id = "claude", title = "Claude Code", icon = "terminal" },
  { id = "grok", title = "Grok", icon = "terminal" },
  { id = "agy", title = "Antigravity", icon = "terminal" },
}

local function folder_items(json)
  local ok, list = pcall(rex.json.decode, json or "[]")
  local items = {}
  for _, dir in ipairs(ok and type(list) == "table" and list or {}) do
    items[#items + 1] = { id = dir, title = dir:match("([^/]+)/*$") or dir, subtitle = dir, icon = "folder" }
  end
  return items
end

local function is_dir(path)
  local r = rex.exec({ "/bin/test", "-d", path })
  return r ~= nil and r.ok
end

rex.action{
  name = "agentdesk_new",
  title = "New Agent Session…",
  args = { projects = "string?" },
  run = function(_, args)
    local dir = rex.ui.pick{
      title = "Start an agent in which folder?",
      placeholder = "Filter, or type a full path",
      items = folder_items(args.projects), allow_other = true,
    }
    if dir == nil then return end
    if type(dir) == "table" then dir = dir.text end
    dir = dir:gsub("^~", HOME):gsub("/+$", "")
    if dir:sub(1, 1) ~= "/" or not is_dir(dir) then return warn("new session", "not a folder: " .. dir) end
    local agent = rex.ui.pick{ title = "Which agent?", items = AGENT_ITEMS }
    if agent == nil then return end
    local ok, err = core.open(dir, agent, dir:match("([^/]+)$") or dir)
    if not ok then warn("starting " .. agent, err) end
  end,
}

rex.action{
  name = "agentdesk_front_desk",
  title = "Front Desk",
  run = function()
    for _, e in ipairs(live_agents()) do
      if e.front_desk then return focus(e) end
    end
    local ok, err = core.open(core.FRONT_DESK_DIR, FRONT_DESK_AGENT, core.FRONT_DESK_LABEL)
    if not ok then warn("starting the Front Desk", err) end
  end,
}
