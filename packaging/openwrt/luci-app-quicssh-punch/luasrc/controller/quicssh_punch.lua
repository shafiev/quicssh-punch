module("luci.controller.quicssh_punch", package.seeall)

local http = require("luci.http")
local i18n = require("luci.i18n")
local tparser = require("luci.template.parser")
local translate = i18n.translate

local LANG_COOKIE = "quicssh_punch_lang"
local LANG_NAMES = { en = "English", ru = "Русский", az = "Azərbaycanca" }
local current_app_lang

local function normalize_lang(lang)
	if type(lang) ~= "string" then
		return nil
	end
	lang = lang:match("^(%a%a)")
	if not lang then
		return nil
	end
	lang = lang:lower()
	return LANG_NAMES[lang] and lang or nil
end

function apply_language()
	local lang = normalize_lang(http.getcookie(LANG_COOKIE))
	if lang then
		if lang == "en" then
			-- make sure an empty English catalog exists so switching back works
			tparser.load_catalog("en", i18n.i18ndir)
		end
		if i18n.setlanguage(lang) then
			current_app_lang = lang
			return lang
		end
	end
	current_app_lang = normalize_lang(_G.L and _G.L.dispatcher and _G.L.dispatcher.lang) or "en"
	return current_app_lang
end

function current_language()
	return current_app_lang or apply_language()
end

function index()
	entry({"admin", "services", "quicssh_punch"}, alias("admin", "services", "quicssh_punch", "settings"), "quicssh-punch", 60).dependent = true
	entry({"admin", "services", "quicssh_punch", "settings"}, cbi("quicssh_punch"), "Settings", 10).leaf = true
	entry({"admin", "services", "quicssh_punch", "nodes"}, call("action_nodes"), "All nodes", 20).leaf = true
end

local function metrics_host_port(addr)
	if not addr or addr == "" then
		return nil, nil
	end
	addr = addr:match("^%s*(.-)%s*$")
	local host, port = addr:match("^%[([^%]]+)%]:(%d+)$")
	if not host then
		host, port = addr:match("^([^:]*):(%d+)$")
	end
	if not port then
		return nil, nil
	end
	if host == "" or host == "0.0.0.0" or host == "*" then
		host = "127.0.0.1"
	elseif host == "::" or host == "::0" then
		host = "::1"
	end
	return host, tonumber(port)
end

local function fetch_metrics()
	local uci = require("luci.model.uci").cursor()
	local addr = uci:get("quicssh-punch", "main", "metrics")
	local host, port = metrics_host_port(addr)
	if not port then
		return nil, addr, translate("Metrics listen address is not configured in quicssh-punch settings.")
	end

	local nixio = require("nixio")
	local jsonc = require("luci.jsonc")
	local family = host:find(":") and "inet6" or "inet"
	local sock = nixio.socket(family, "stream")
	if not sock then
		return nil, addr, translate("Unable to create socket for metrics request.")
	end
	if not sock:setopt("socket", "sndtimeo", 2) or not sock:setopt("socket", "rcvtimeo", 2) then
		sock:close()
		return nil, addr, translate("Unable to set socket timeout.")
	end
	local ok, err = sock:connect(host, port)
	if not ok then
		sock:close()
		return nil, addr, string.format(translate("Metrics server at %s is unreachable: %s"), tostring(addr), tostring(err))
	end
	sock:send("GET /metrics HTTP/1.0\r\nHost: " .. host .. "\r\nConnection: close\r\n\r\n")
	local chunks = {}
	while true do
		local chunk = sock:recv(4096)
		if not chunk or chunk == "" then
			break
		end
		chunks[#chunks + 1] = chunk
	end
	sock:close()

	local raw = table.concat(chunks)
	local status = raw:match("^HTTP/%d+%.%d+ (%d+)")
	if status ~= "200" then
		return nil, addr, string.format(translate("Metrics server returned HTTP %s."), tostring(status or "?"))
	end
	local body = raw:match("\r\n\r\n(.*)$") or raw
	local data = jsonc.parse(body)
	if type(data) ~= "table" then
		return nil, addr, translate("Metrics server returned invalid JSON.")
	end
	return data, addr, nil, body
end

local function fmt_age(ms)
	if not ms or ms < 0 then
		return "-"
	end
	if ms < 1000 then
		return string.format("%d ms", ms)
	end
	local s = math.floor(ms / 1000)
	if s < 60 then
		return string.format("%d s", s)
	end
	if s < 3600 then
		return string.format("%d m %d s", math.floor(s / 60), s % 60)
	end
	return string.format("%d h %d m", math.floor(s / 3600), math.floor((s % 3600) / 60))
end

function action_nodes()
	apply_language()
	local data, addr, err, raw_json = fetch_metrics()
	local summary = {
		metrics_addr = addr,
		error = err,
	}
	local peers = {}

	if data then
		local function field(v)
			if v == nil or v == "" then
				return "-"
			end
			return tostring(v)
		end
		summary.role = tostring(data.role or "-")
		summary.configured_role = tostring(data.configured_role or "-")
		local mode = data.mode or (data.vpn_enabled and "vpn" or "ssh")
		summary.mode = mode == "vpn" and translate("VPN tunnel (TUN) + SSH relay") or translate("SSH relay only")
		summary.vpn_enabled = data.vpn_enabled and translate("yes") or translate("no")
		local vmode = data.vpn_mode
		if not vmode then
			if data.vpn_enabled then
				vmode = data.vpn_l2 and "l2" or "l3"
			else
				vmode = "off"
			end
		end
		if vmode == "l2" then
			summary.vpn_mode = translate("L2 TAP")
		elseif vmode == "l3" then
			summary.vpn_mode = translate("L3 TUN")
		else
			summary.vpn_mode = translate("Disabled")
		end
		summary.vpn_interface = field(data.vpn_interface)
		summary.vpn_addr = field(data.vpn_addr)
		summary.vpn_bridge = field(data.vpn_bridge)
		summary.vpn_peer = field(data.vpn_peer)
		summary.vpn_mtu = field(data.vpn_mtu)
		summary.vpn_plain = data.vpn_enabled and (data.vpn_plain and translate("Unencrypted (insecure)") or translate("Encrypted")) or "-"
		summary.vpn_routes = "-"
		if type(data.vpn_routes) == "table" then
			local parts = {}
			for _, r in ipairs(data.vpn_routes) do
				parts[#parts + 1] = tostring(r)
			end
			if #parts > 0 then
				summary.vpn_routes = table.concat(parts, ", ")
			end
		elseif type(data.vpn_routes) == "string" and data.vpn_routes ~= "" then
			summary.vpn_routes = tostring(data.vpn_routes)
		end
		summary.vpn_rx_pkts = tostring(data.vpn_rx_pkts or 0)
		summary.vpn_tx_pkts = tostring(data.vpn_tx_pkts or 0)
		summary.vpn_rx_bytes = tostring(data.vpn_rx_bytes or 0)
		summary.vpn_tx_bytes = tostring(data.vpn_tx_bytes or 0)
		summary.vpn_dropped = tostring(data.vpn_dropped or 0)
		summary.public = tostring(data.public or "-")
		summary.nat_type = tostring(data.nat_type or "-")
		summary.peer = (data.peer and data.peer ~= "") and tostring(data.peer) or "-"
		summary.using_relay = data.using_relay and translate("yes") or translate("no")
		summary.peer_count = tostring(data.peer_count or 0)
		summary.packets_from_peer = tostring(data.packets_from_peer or 0)
		summary.packets_to_peer = tostring(data.packets_to_peer or 0)
		local lastPkt = tonumber(data.last_peer_packet)
		if lastPkt and lastPkt > 0 then
			local age = os.time() - math.floor(lastPkt / 1000000000)
			summary.last_peer_packet = fmt_age(math.max(age, 0) * 1000)
		else
			summary.last_peer_packet = "-"
		end
		summary.last_rtt = (data.last_rtt_us and data.last_rtt_us > 0)
			and string.format("%.1f ms", data.last_rtt_us / 1000) or "-"
		summary.last_rtt_us = tostring(data.last_rtt_us or 0)
		summary.rendezvous_failures = tostring(data.rendezvous_failures or 0)
		local conflicts = {}
		if type(data.role_conflicts) == "table" then
			for k, v in pairs(data.role_conflicts) do
				conflicts[#conflicts + 1] = tostring(k) .. "=" .. tostring(v)
			end
		end
		summary.role_conflicts = #conflicts > 0 and table.concat(conflicts, ", ") or "-"
		if type(data.peers) == "table" then
			for i, p in ipairs(data.peers) do
				local rtt = "-"
				if p.rtt_us and p.rtt_us > 0 then
					rtt = string.format("%.1f ms", p.rtt_us / 1000)
				end
				peers[#peers + 1] = {
					name = (p.name and p.name ~= "") and tostring(p.name) or "-",
					endpoint = tostring(p.endpoint or "-"),
					state = tostring(p.state or "-"),
					online = p.online and translate("yes") or translate("no"),
					rtt = rtt,
					rx = tostring(p.rx or 0),
					tx = tostring(p.tx or 0),
					last_packet = fmt_age(p.last_packet_ms),
					announced = fmt_age(p.announced_ms),
				}
			end
		end
	end

	require("luci.template").render("quicssh_punch/nodes", {
		summary = summary,
		peers = peers,
		metrics_error = err or false,
		metrics_addr = addr,
		raw_json = raw_json,
	})
end
