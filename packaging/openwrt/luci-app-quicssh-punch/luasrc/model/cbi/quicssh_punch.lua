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
