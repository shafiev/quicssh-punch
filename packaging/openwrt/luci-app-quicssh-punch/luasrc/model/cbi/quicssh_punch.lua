require("luci.controller.quicssh_punch").apply_language()

m = Map("quicssh-punch", translate("quicssh-punch"),
	translate("UDP hole-punch relay for quicssh (STUN + ntfy.sh rendezvous)."))

m:append(Template("quicssh_punch/lang"))

s = m:section(TypedSection, "quicssh-punch", translate("Settings"))
s.anonymous = true
s.addremove = false

enabled = s:option(Flag, "enabled", translate("Enabled"))
enabled.rmempty = false

port = s:option(Value, "port", translate("UDP port"))
port.datatype = "port"
port.default = "44433"

role = s:option(Value, "role", translate("Role"))
role:value("A", translate("Server (A)"))
role:value("B", translate("Client (B)"))
role.default = "A"
role.rmempty = false
role.maxlength = 64
role.combobox_manual = translate("New role name")
role.description = translate("Choose A or B, or type a unique new role name and press Enter.")
role.validate = function(self, value)
	if type(value) ~= "string" then
		return nil, translate("Role is required.")
	end
	value = value:match("^%s*(.-)%s*$")
	if value == "" or #value > 64 or value:match("[%s%c]") then
		return nil, translate("Role must be a single word, up to 64 characters.")
	end
	return value
end

mode = s:option(ListValue, "mode", translate("Mode"))
mode:value("vpn", translate("VPN tunnel (TUN) + SSH relay"))
mode:value("ssh", translate("SSH relay only"))
mode.default = "vpn"
mode.rmempty = false
mode.description = translate("VPN mode creates a TUN interface, carries IP packets over the punched UDP path, and requires a Shared secret unless Disable encryption is checked.")

vpn_addr = s:option(Value, "vpn_addr", translate("VPN tunnel address (CIDR)"))
vpn_addr.placeholder = "10.250.0.1/24"
vpn_addr.rmempty = true
vpn_addr.description = translate("Unique tunnel IPv4 address per device: server 10.250.0.1/24, clients 10.250.0.2/24, 10.250.0.3/24, ... Optional when L2 TAP is attached to a bridge; leave empty if bridging.")
vpn_addr.validate = function(self, value)
	if value == nil then
		return ""
	end
	if type(value) ~= "string" then
		return nil, translate("VPN tunnel address is required.")
	end
	value = value:match("^%s*(.-)%s*$")
	if value == "" then
		return ""
	end
	if not value:match("^%d+%.%d+%.%d+%.%d+/%d+$") then
		return nil, translate("Enter an IPv4 CIDR such as 10.250.0.1/24.")
	end
	return value
end

vpn_routes = s:option(Value, "vpn_routes", translate("VPN routes (CIDR, comma-separated)"))
vpn_routes.placeholder = "10.144.0.0/16,192.168.88.0/24"
vpn_routes.rmempty = true
vpn_routes.description = translate("Optional remote networks routed through the VPN tunnel on this device.")

vpn_l2 = s:option(Flag, "vpn_l2", translate("L2 TAP mode (Linux/OpenWrt only)"))
vpn_l2.default = "0"
vpn_l2.rmempty = false
vpn_l2.description = translate("Carry Ethernet frames over a TAP device instead of L3 IP on a TUN; both peers must enable it. Not supported on macOS or Windows.")

vpn_bridge = s:option(Value, "vpn_bridge", translate("Bridge interface for L2 TAP (optional)"))
vpn_bridge.placeholder = "br-lan"
vpn_bridge.rmempty = true
vpn_bridge.description = translate("Attach the L2 TAP to an existing Linux/OpenWrt bridge such as br-lan. Leave empty to use vpn_addr on the TAP, or clear vpn_addr when bridging.")

vpn_peer = s:option(Value, "vpn_peer", translate("VPN gateway peer (optional)"))
vpn_peer.placeholder = "10.144.0.1:44433"
vpn_peer.rmempty = true
vpn_peer.description = translate("Optional IP:port for VPN frames when the punched public endpoint is unreachable (e.g. same-NAT hairpin); leave empty to use the punched peer.")

vpn_plain = s:option(Flag, "vpn_plain", translate("Disable VPN encryption"))
vpn_plain.default = "0"
vpn_plain.rmempty = false
vpn_plain.description = translate("Sends IP packets unencrypted for slightly lower overhead. Insecure: use only on trusted paths.")

topic = s:option(Value, "topic", translate("ntfy topic"))
topic.rmempty = true

rendezvous = s:option(Value, "rendezvous", translate("ntfy server base URL"))
rendezvous.placeholder = "https://ntfy.sh"
rendezvous.rmempty = true

target = s:option(Value, "target", translate("Target (server mode)"))
target.placeholder = "127.0.0.1:4433"
target.rmempty = true

peer = s:option(Value, "peer", translate("Static peer (testing)"))
peer.rmempty = true

stun = s:option(Value, "stun", translate("Primary STUN server"))
stun.default = "stun.l.google.com:19302,stun.rtc.yandex.net:3478,stun.chat.bilibili.com:3478,stun.nextcloud.com:3478,stun.miwifi.com:3478"
stun.placeholder = "stun.example.com:3478"
stun.rmempty = true

stun2 = s:option(Value, "stun2", translate("Secondary STUN server"))
stun2.default = "stun1.l.google.com:19302,stun.sipnet.ru:3478,stun.miwifi.com:3478,stun.douyucdn.cn:18000,stun.telnyx.com:3478"
stun2.placeholder = "stun2.example.com:3478"
stun2.rmempty = true

relay = s:option(Value, "relay", translate("Relay fallback address"))
relay.rmempty = true

secret = s:option(Value, "secret", translate("Shared secret"))
secret.password = true
secret.rmempty = true

metrics = s:option(Value, "metrics", translate("Metrics listen address"))
metrics.placeholder = "127.0.0.1:9090"
metrics.rmempty = true

return m
