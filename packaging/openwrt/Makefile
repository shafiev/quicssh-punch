include $(TOPDIR)/rules.mk

PKG_NAME:=quicssh-punch
PKG_VERSION:=1.2.0
PKG_RELEASE:=1

PKG_SOURCE:=$(PKG_NAME)-$(PKG_VERSION).tar.gz
PKG_SOURCE_URL:=https://codeload.github.com/shafiev/quicssh-punch/tar.gz/v$(PKG_VERSION)?
PKG_HASH:=70ec7f7b42f9af7857504a3f3df8c38bb405c82cc89d978e9e31e509cefcc50e

PKG_MAINTAINER:=Naim Shafiev <shafiev@gmail.com>
PKG_LICENSE:=AGPL-3.0-only
PKG_LICENSE_FILES:=LICENSE

PKG_BUILD_DEPENDS:=golang/host
PKG_BUILD_PARALLEL:=1
PKG_BUILD_FLAGS:=no-mips16

GO_PKG:=quicssh-punch
GO_PKG_BUILD_PKG:=quicssh-punch

include $(INCLUDE_DIR)/package.mk
include $(TOPDIR)/feeds/packages/lang/golang/golang-package.mk

define Build/Prepare
	$(call Build/Prepare/Default)
	mkdir -p $(PKG_BUILD_DIR)/quicssh-src
	$(CP) ./quicssh-src/. $(PKG_BUILD_DIR)/quicssh-src/
endef

define Build/Compile
	$(call GoPackage/Build/Compile)
	cd $(PKG_BUILD_DIR)/quicssh-src && \
		$(GO_PKG_VARS) go build -mod=vendor -trimpath -ldflags "-s -w" -o $(PKG_BUILD_DIR)/quicssh .
endef

define Package/quicssh-punch
  SECTION:=net
  CATEGORY:=Network
  TITLE:=UDP hole-punch relay for quicssh
  URL:=https://github.com/shafiev/quicssh-punch
  DEPENDS:=$(GO_ARCH_DEPENDS)
endef

define Package/quicssh-punch/description
  Punches a fixed-port UDP hole through NAT (STUN + ntfy.sh rendezvous)
  and relays QUIC through it, so quicssh works without a public IPv4
  address.
endef

define Package/quicssh-punch/conffiles
/etc/config/quicssh-punch
endef

define Package/quicssh-punch/install
	$(INSTALL_DIR) $(1)/usr/bin
	$(INSTALL_BIN) $(GO_PKG_BUILD_BIN_DIR)/quicssh-punch $(1)/usr/bin/
	$(INSTALL_BIN) $(PKG_BUILD_DIR)/quicssh $(1)/usr/bin/
	$(INSTALL_DIR) $(1)/etc/init.d
	$(INSTALL_BIN) ./files/quicssh-punch.init $(1)/etc/init.d/quicssh-punch
	$(INSTALL_BIN) ./files/quicssh-server.init $(1)/etc/init.d/quicssh-server
	$(INSTALL_DIR) $(1)/etc/config
	$(INSTALL_CONF) ./files/quicssh-punch.config $(1)/etc/config/quicssh-punch
	$(INSTALL_DIR) $(1)/etc/uci-defaults
	$(INSTALL_BIN) ./files/99-quicssh-punch-vpn $(1)/etc/uci-defaults/99-quicssh-punch-vpn
	$(INSTALL_DIR) $(1)/etc/nftables.d
	$(INSTALL_DATA) ./files/20-quicssh-punch-vpn.nft $(1)/etc/nftables.d/20-quicssh-punch-vpn.nft
endef

define Package/quicssh-punch/postinst
#!/bin/sh
[ -n "$${IPKG_INSTROOT}" ] || {
	[ -x /etc/uci-defaults/99-quicssh-punch-vpn ] && /etc/uci-defaults/99-quicssh-punch-vpn
	[ -x /etc/init.d/firewall ] && /etc/init.d/firewall reload
	/etc/init.d/quicssh-server enable
	/etc/init.d/quicssh-server restart
	[ -x /etc/init.d/quicssh-punch ] && {
		/etc/init.d/quicssh-punch enable
		/etc/init.d/quicssh-punch restart
	}
}
exit 0
endef

$(eval $(call BuildPackage,quicssh-punch))
