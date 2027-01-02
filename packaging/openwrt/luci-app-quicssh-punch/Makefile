include $(TOPDIR)/rules.mk

PKG_NAME:=luci-app-quicssh-punch
PKG_VERSION:=1.0.3
PKG_RELEASE:=12

PKG_MAINTAINER:=Naim Shafiev <shafiev@gmail.com>
LUCI_MAINTAINER:=Naim Shafiev <shafiev@gmail.com>
PKG_LICENSE:=AGPL-3.0-only

LUCI_TITLE:=LuCI support for quicssh-punch
LUCI_DEPENDS:=+luci-base +quicssh-punch
LUCI_PKGARCH:=all
# Azerbaijani is not yet in the upstream LuCI language list
LUCI_LANG.az:=Azərbaycanca (Azerbaijani)

include $(TOPDIR)/feeds/luci/luci.mk

# call BuildPackage
$(eval $(call BuildPackage,$(PKG_NAME)))
