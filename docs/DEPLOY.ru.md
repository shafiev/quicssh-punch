# Руководство по развертыванию (quicssh-punch)

Этот документ описывает развертывание `quicssh-punch` на Linux, OpenWrt, macOS и Windows, а также в Docker.
`quicssh-punch` — UDP hole puncher/relay для работы с `quicssh`.

## 1. Предварительные требования

- Общий rendezvous-топик для обеих сторон (например, `punch-<random>`) — чтобы знать, какой UDP-порт открыт на стороне провайдера.
- Одна сторона — в **server mode** (`-target` указывает на локальный `quicssh`-сервер).
- Другая сторона — в **client mode** (без `-target`).
- Одинаковый UDP-порт на обеих сторонах (например, `44433`).
- Разрешенный исходящий UDP-трафик к STUN и rendezvous-серверу (ntfy.sh по умолчанию).

Пример топика:

```sh
TOPIC="punch-$(openssl rand -hex 8)"
echo "$TOPIC"
```

## 2. Сборка

### Linux (локальная машина)

```sh
git clone https://github.com/shafiev/quicssh-punch.git
cd quicssh-punch
go build -o quicssh-punch .
```

### Кросс-сборка для OpenWrt (пример для aarch64)

```sh
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 \
  go build -trimpath -ldflags "-s -w" -o quicssh-punch-linux-arm64 .
```

Другие распространенные цели сборки:

```sh
# OpenWrt x86_64
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o quicssh-punch-linux-amd64 .

# OpenWrt arm (32-bit)
GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -o quicssh-punch-linux-armv7 .

# macOS arm64
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -o quicssh-punch-macos-arm64 .
```

## 3. Развертывание на Linux (systemd)

### Серверная сторона (роутер/хост с `quicssh`-сервером)

Установка бинарника:

```sh
sudo cp quicssh-punch /usr/local/bin/quicssh-punch
sudo chmod 755 /usr/local/bin/quicssh-punch
```

Создайте `/etc/systemd/system/quicssh-punch.service`:

```ini
[Unit]
Description=quicssh UDP hole-punch relay (ntfy rendezvous)
After=network-online.target
Wants=network-online.target

[Service]
User=root
ExecStart=/usr/local/bin/quicssh-punch -port 44433 -role A -topic punch-XXXX -target 10.144.1.1:4433 -metrics 127.0.0.1:9090
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
```

Включение и запуск:

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now quicssh-punch
sudo systemctl status quicssh-punch
```

### Клиентская сторона (ноутбук/удаленная машина)

```sh
sudo cp quicssh-punch /usr/local/bin/quicssh-punch
sudo chmod 755 /usr/local/bin/quicssh-punch
/usr/local/bin/quicssh-punch -port 44433 -role B -topic punch-XXXX -metrics 127.0.0.1:9090
```

Или как пользовательский юнит systemd с `-role B` без `-target`.

### Пример конфигурации SSH

```sshconfig
Host openwrt-punch
    HostName 10.144.1.1
    User root
    IdentityFile ~/.ssh/id_rsa
    IdentitiesOnly yes
    BatchMode yes
    ConnectTimeout 30
    ProxyCommand /usr/local/bin/quicssh client --addr 127.0.0.1:44433 --servercert ~/.ssh/quicssh-server.crt --no-passthrough
```

`~/.ssh/quicssh-server.crt` — сертификат, который пакет создаёт на роутере в
`/etc/quicssh/server.crt`; сначала скопируйте его по SSH:

```sh
ssh root@ROUTER 'cat /etc/quicssh/server.crt' > ~/.ssh/quicssh-server.crt
```

Подключение:

```sh
ssh openwrt-punch
```

## 4. Развертывание на OpenWrt

### Вариант A: ручная установка бинарника

1. Соберите или скачайте бинарник нужной архитектуры.
2. Скопируйте на роутер:

```sh
scp quicssh-punch-linux-arm64 root@ROUTER:/tmp/quicssh-punch.new
```

Если `scp`/`sftp` недоступны, передайте файл через stdin SSH:

```sh
ssh root@ROUTER 'cat > /tmp/quicssh-punch.new' < quicssh-punch-linux-arm64
```

3. Установите и перезапустите:

```sh
ssh root@ROUTER '
cp /usr/bin/quicssh-punch /tmp/quicssh-punch.old
/etc/init.d/quicssh-punch stop
cp /tmp/quicssh-punch.new /usr/bin/quicssh-punch
chmod 755 /usr/bin/quicssh-punch
/etc/init.d/quicssh-punch start
/etc/init.d/quicssh-punch status
'
```

### Вариант B: пакет OpenWrt

Используйте `packaging/openwrt/` в buildroot или в package feed.

```sh
./scripts/feeds update -a
./scripts/feeds install -a
make menuconfig   # Network -> quicssh-punch
make package/quicssh-punch/compile V=s
```

Установите полученный пакет `.apk` (`apk add ./quicssh-punch-*.apk` на OpenWrt 25.12+; `opkg install` — только на 24.10 и старше), затем настройте:

```sh
uci set quicssh-punch.main.enabled='1'
uci set quicssh-punch.main.role='A'
uci set quicssh-punch.main.topic='punch-<random>'
uci set quicssh-punch.main.target='127.0.0.1:4433'
uci commit quicssh-punch
/etc/init.d/quicssh-punch enable
/etc/init.d/quicssh-punch start
```

Пакет также устанавливает и включает `quicssh-server` на `127.0.0.1:4433`
с самоподписанным сертификатом в `/etc/quicssh/server.crt`. Скопируйте этот
сертификат на клиент и закрепите его через `--servercert`:

```sh
ssh root@ROUTER 'cat /etc/quicssh/server.crt' > ~/.ssh/quicssh-server.crt
```

Используйте на клиенте ту же версию `tsuna/quicssh`, что и на сервере; старый
клиент `moul/quicssh` несовместим. Добавьте `--no-passthrough`, чтобы
`scp`/`rsync`/`sftp` не обходили QUIC-релей.
Для клиентской стороны оставьте `target` пустым и установите `role` в `'B'`.

### Рабочий пример для OpenWrt (tsuna/quicssh)

Сторона роутера (уже описана выше):

```sh
uci set quicssh-punch.main.enabled='1'
uci set quicssh-punch.main.role='A'
uci set quicssh-punch.main.topic='punch-<random>'
uci set quicssh-punch.main.target='127.0.0.1:4433'
uci commit quicssh-punch
/etc/init.d/quicssh-punch enable
/etc/init.d/quicssh-punch start
```

Сторона клиента (используйте тот же topic):

```sh
# Запустите локальный punch-релей и оставьте его работать.
quicssh-punch -port 44433 -role B -topic 'punch-<random>' -metrics 127.0.0.1:9090

# Один раз скопируйте сертификат роутера.
ssh root@ROUTER 'cat /etc/quicssh/server.crt' > ~/.ssh/quicssh-server.crt
```

Подключение без изменения `~/.ssh/config`:

```sh
ssh -p 44433 \
  -o 'ProxyCommand=quicssh client --addr %h:%p --servercert ~/.ssh/quicssh-server.crt --no-passthrough' \
  -o ControlMaster=auto -o ControlPersist=60 -C \
  -o ServerAliveInterval=15 -o ServerAliveCountMax=3 \
  -o ConnectTimeout=15 \
  root@127.0.0.1 'echo ok'
```

`quicssh` должен быть клиентом `tsuna/quicssh`; `--servercert` обязателен, а
`--no-passthrough` не даёт `scp`/`rsync`/`sftp` обходить QUIC-релей. Та же
команда работает через `Host openwrt-punch` после добавления `ProxyCommand`
из предыдущего раздела в `~/.ssh/config`. После завершения команды может
появиться косметическая строка `Error: EOF`; код возврата SSH всё равно `0`.

CI публикует `.apk` для OpenWrt только для `qualcommax/ipq807x`
(`aarch64_cortex-a53`). Для `x86/64` или другой платформы соберите тот же
пакет из `packaging/openwrt/` с помощью SDK соответствующей платформы или
используйте отдельный бинарник `quicssh-punch-openwrt-x86_64` из релиза
(вариант A).

LuCI-приложение добавляет **Services → quicssh-punch → All nodes**: страница
читает metrics-сервер, заданный в
`uci set quicssh-punch.main.metrics='127.0.0.1:9090'` (или `0.0.0.0:9090` для
доступа из LAN), и показывает все известные узлы. Роль и параметры подключения
можно задать на
[странице настроек LuCI](https://10.144.1.1/cgi-bin/luci/admin/services/quicssh_punch/settings).

## 4a. Режим VPN (L3 TUN)

`-vpn` добавляет IP-туннель поверх уже пробитого UDP-сокета и работает
параллельно с SSH-ретрансляцией. Один узел выбирается шлюзом (`-role A`,
обычно OpenWrt-роутер), остальные — клиентами (`-role B`).

Требования:

- Root / Administrator (Linux `/dev/net/tun`, macOS `utun`, Windows
  `wintun.dll` и запуск от администратора/службы); в systemd можно запускать
  от root или добавить `AmbientCapabilities=CAP_NET_ADMIN` при `User=`.
- Уникальный IPv4-адрес туннеля на каждом устройстве в одной подсети:
  шлюз `10.250.0.1/24`, клиенты `10.250.0.2/24`, `10.250.0.3/24`, ...
- Одинаковый `-secret` на всех устройствах (обязателен, если явно не включён
  `-vpn-plain`).
- Необязательный режим L2 TAP (`-vpn-l2`, только Linux/OpenWrt) требует
  включения на обоих концах и либо `-vpn-addr`, либо `-vpn-bridge`.

### Сервер / шлюз

```sh
sudo quicssh-punch -port 44433 -role A -topic punch-XXXX \
  -secret 'shared-secret' -target 127.0.0.1:4433 \
  -vpn -vpn-addr 10.250.0.1/24
```

Шлюз пересылает трафик в свою LAN/ZeroTier/WAN при включённом IP forwarding
(в OpenWrt включён по умолчанию) и разрешении firewall для `qsvpn0`; пакет
OpenWrt настраивает это автоматически (см. ниже). Если у шлюза уже есть
маршруты к удалённым подсетям клиента, `-vpn-routes` на шлюзе оставьте пустым.

### Клиент

```sh
sudo quicssh-punch -port 44433 -role B -topic punch-XXXX \
  -secret 'shared-secret' \
  -vpn -vpn-addr 10.250.0.2/24 \
  -vpn-routes 192.168.88.0/24,192.168.1.0/24
```

`-vpn-routes` — CIDR-сети через запятую, маршрутизируемые в туннель на этом
устройстве (в Linux используется `ip route replace`, поэтому существующий
маршрут с тем же префиксом перезаписывается). Проверьте `ping 10.250.0.1`, затем
хост за шлюзом, например `192.168.88.1`. Клиенту стоит отправить трафик первым,
чтобы шлюз выучил его IP для обратных пакетов и пересылки между клиентами.
Поддерживаются только IPv4-адреса туннеля.

### Режим L2 TAP (Linux/OpenWrt)

В Linux и OpenWrt `-vpn-l2` создаёт TAP-устройство, передающее кадры Ethernet
(ARP, broadcast, multicast, IPv4/IPv6 с VLAN-тегами), вместо L3 TUN. Режим
нужно включить на обоих концах. Используйте `-vpn-bridge <name>`, чтобы
подключить TAP к существующему мосту (например `br-lan`), либо не указывайте
его и оставьте `-vpn-addr` для TAP с IP-адресом без моста. При `-vpn-bridge`
параметр `-vpn-addr` необязателен; если задан, адрес назначается TAP (и тем
самым мосту).

```sh
# Linux-шлюз: подключить TAP к br-lan
sudo quicssh-punch -port 44433 -role A -topic punch-XXXX \
  -secret 'shared-secret' -target 127.0.0.1:4433 \
  -vpn -vpn-l2 -vpn-bridge br-lan
```

```sh
# OpenWrt UCI: одинаково на обоих роутерах (подсети LAN не должны пересекаться)
uci set quicssh-punch.main.mode='vpn'
uci set quicssh-punch.main.vpn_l2='1'
uci set quicssh-punch.main.vpn_bridge='br-lan'
uci delete quicssh-punch.main.vpn_addr   # необязательно при мосте
uci commit quicssh-punch
/etc/init.d/quicssh-punch restart
```

Код запоминает MAC-адреса источников входящих VPN-кадров и маршрутизирует
unicast-ответы по MAC; на шлюзе (`-role A`) broadcast/multicast и неизвестный
unicast рассылаются всем изученным L2-пирам. Клиенты отправляют такие кадры на
`-vpn-peer`, если он задан, иначе на шлюз. MTU L2 по умолчанию также 1280;
на пути с MTU 1500 задайте `-vpn-mtu 1400` или сравняйте с MTU моста.
Мостовое объединение объединяет broadcast-домены: используйте непересекающиеся
подсети, продумайте DHCP/DNS и избегайте петель и нескольких шлюзов. При
мостовом режиме в OpenWrt зона firewall `qsvpn` не используется (TAP входит в
мост/LAN-зону), а `/etc/uci-defaults/99-quicssh-punch-vpn` не создаёт её, если
во время запуска скрипта заданы `vpn_l2=1` и `vpn_bridge`. Если переводите
установленный L3 на мостовой L2, удалите `firewall.qsvpn`,
`firewall.qsvpn_lan`, `firewall.qsvpn_wan` и перезагрузите firewall; правило nft
`qsvpn_masq` совпадает только с трафиком, входящим в `qsvpn0`, и не влияет на
мостовой трафик. macOS и Windows поддерживают только L3 TUN.

Рекомендации для L2-моста:

- Предпочитайте L3 TUN, если не нужен именно L2 (одна подсеть, DHCP/DNS/avahi/
  WOL или не-IP протоколы).
- Подключайте TAP к выделенному изолированному мосту или отдельной VLAN, но не
  к WAN-интерфейсу; L3-зоны firewall не фильтруют мостовой трафик так же.
- Используйте непересекающиеся подсети/IP и один DHCP-сервер/шлюз на
  broadcast-домен; не соединяйте мостом площадки с одинаковой LAN-подсетью или
  IP роутера.
- Держите L2-домен небольшим: broadcast/multicast/неизвестный unicast
  рассылается всем изученным пирам и может насытить медленный канал.
- Согласуйте MTU на обоих концах (`-vpn-mtu 1400` для пути 1500 или MTU моста);
  в L2 нет PMTU discovery, поэтому слишком большие кадры теряются или
  фрагментируются.
- Избегайте петель; включайте STP на мостах с резервными путями и следите за
  `vpn_rx_*`, `vpn_tx_*`, `vpn_dropped` и счётчиками интерфейсов.
- Задавайте прямой низколатентный `-vpn-peer` (LAN/прямой overlay), если
  пробитый endpoint недоступен: relay-пути увеличивают задержку.

### VPN-шлюз/пир (необязательно)

Обычно VPN-кадры идут по пробитому пути: клиент отправляет на endpoint,
объявленный для роли `A` (шлюз), а шлюз запоминает исходный адрес каждого
клиента по входящим VPN-кадрам и отвечает туда же. `-vpn-peer IP:port` (UCI
`vpn_peer`, LuCI **VPN-шлюз/пир (необязательно)**) переопределяет только адрес
назначения исходящих VPN-кадров на устройстве, где задан. SSH-ретрансляция,
rendezvous и punching не меняются.

Задавайте на клиенте, если пробитый endpoint с него недоступен: два устройства
за одним NAT без hairpin, закрытый публичный путь или топология, где шлюз
доступен только через другой интерфейс. Укажите достижимый IP шлюза и UDP-порт
его `quicssh-punch`, например `192.168.1.2:44433` в той же LAN или прямой
адрес ZeroTier/LAN. Оставляйте пустым на шлюзе и в обычных сценариях (шлюз сам
узнаёт обратные привязки). Предпочитайте прямой LAN/L2-путь, когда устройства
рядом: в тестах relay-путь через ZeroTier добавлял ~150 мс, тогда как прямой
LAN — ~1–5 мс. Меняйте значение при изменении адреса шлюза. Это переопределение
адреса, а не дополнительное шифрование: `-secret` должен оставаться общим и
защищённым.

### OpenWrt / LuCI

Конфигурация по умолчанию включает VPN на адресе шлюза `10.250.0.1/24`. На
остальных устройствах задайте уникальный адрес:

```sh
uci set quicssh-punch.main.mode='vpn'          # или 'ssh' — отключить VPN
uci set quicssh-punch.main.vpn_addr='10.250.0.2/24'
uci set quicssh-punch.main.vpn_routes='192.168.88.0/24,192.168.1.0/24'
uci set quicssh-punch.main.vpn_peer=''       # необязательный адрес шлюза
uci set quicssh-punch.main.vpn_l2='0'          # 1 = L2 TAP (только Linux/OpenWrt)
uci set quicssh-punch.main.vpn_bridge=''       # необязательный мост, e.g. br-lan
uci set quicssh-punch.main.vpn_plain='0'       # 1 = без шифрования (небезопасно)
uci commit quicssh-punch
/etc/init.d/quicssh-punch restart
```

В LuCI есть поля **Режим** (по умолчанию `VPN-туннель (TUN) + SSH-ретрансляция`),
**Адрес VPN-туннеля (CIDR)**, **Маршруты VPN**, **VPN-шлюз/пир (необязательно)**
(`vpn_peer`), **Режим L2 TAP (только Linux/OpenWrt)** (`vpn_l2`),
**Интерфейс моста для L2 TAP (необязательно)** (`vpn_bridge`) и **Отключить
шифрование VPN**. Пакет устанавливает `/etc/uci-defaults/99-quicssh-punch-vpn`
(создаёт зону firewall `qsvpn`, forwarding `qsvpn -> lan` и `qsvpn -> wan`) и
`/etc/nftables.d/20-quicssh-punch-vpn.nft` (masquerade для `10.250.0.0/24`,
выходящего из `qsvpn0`). При смене подсети туннеля обновите исходный CIDR в
этом `.nft`-файле и перезагрузите firewall. Скрипт также отключает IPv4
`send_redirects` для корректной работы маршрутизации между туннельными пирами.
Страница LuCI **All nodes** показывает `mode`, `vpn_mode`, `vpn_interface`,
`vpn_addr`, `vpn_bridge`, `vpn_peer`, `vpn_mtu`, `vpn_routes`, шифрование,
счётчики и потери; те же поля есть в `/metrics`: `mode`, `vpn_mode`,
`vpn_interface`, `vpn_addr`, `vpn_bridge`, `vpn_peer`, `vpn_mtu`, `vpn_routes`,
`vpn_l2`, `vpn_plain`, `vpn_rx_*`/`vpn_tx_*`/`vpn_dropped`.

### Пошаговая инструкция по развертыванию

Перед изменением рабочего роутера сделайте резервную копию
`/etc/config/quicssh-punch` и настроек firewall и держите второй путь доступа
(ZeroTier/LAN/консоль) на случай, если перезагрузка firewall оборвёт SSH.
Никогда не выводите общий секрет в логи, тикеты или коммиты.

**A. Маршрутизируемый L3 VPN (шлюз + клиенты)**

1. **Спланируйте адреса и установите ПО.** Установите пакет или скопируйте
   бинарник/init-скрипты на оба узла. Выберите один шлюз (`-role A`, обычно
   OpenWrt-роутер с доступом в LAN) и уникальные IPv4-адреса туннеля в одной
   подсети: `10.250.0.1/24` шлюз, `10.250.0.2/24`, `10.250.0.3/24`, ... клиенты.
   На обоих концах должны совпадать `-secret` и топик; для VPN нужны
   root/`CAP_NET_ADMIN` и `/dev/net/tun` (в systemd добавьте
   `AmbientCapabilities=CAP_NET_ADMIN`; в Linux установите `iproute2`).
2. **Настройте шлюз** (OpenWrt UCI):

   ```sh
   uci set quicssh-punch.main.mode='vpn'
   uci set quicssh-punch.main.vpn_addr='10.250.0.1/24'
   uci set quicssh-punch.main.vpn_routes=''
   uci set quicssh-punch.main.vpn_plain='0'
   uci commit quicssh-punch
   /etc/init.d/quicssh-punch restart
   ```

   Проверьте `/etc/init.d/quicssh-punch status`, `ip -br addr show qsvpn0` и
   `logread | grep 'vpn:'` (ожидается `l2=false`, `encrypted=true`).
   Оставляйте `vpn_routes` пустым на шлюзе, если у него уже есть маршруты в
   свою LAN.
3. **Настройте клиент** с собственным уникальным `vpn_addr` и только нужными
   удалёнными CIDR:

   ```sh
   uci set quicssh-punch.main.mode='vpn'
   uci set quicssh-punch.main.vpn_addr='10.250.0.2/24'
   uci set quicssh-punch.main.vpn_routes='192.168.88.0/24'
   uci commit quicssh-punch
   /etc/init.d/quicssh-punch restart
   ```

   Если пробитый публичный endpoint с клиента недоступен (два устройства за
   одним NAT без hairpin, закрытый публичный путь), задайте на клиенте
   `vpn_peer` — достижимый `IP:port` шлюза (например LAN-адрес
   `192.168.1.2:44433` или прямой адрес ZeroTier). На шлюзе `vpn_peer`
   оставляйте пустым. **Подводный камень:** relay-путь через ZeroTier работает,
   но может добавить ~150 мс; измеряйте задержку и предпочитайте прямой LAN-путь,
   когда устройства рядом.
4. **Firewall и forwarding.** В OpenWrt
   `/etc/uci-defaults/99-quicssh-punch-vpn` создаёт зону `qsvpn` с forwarding
   `qsvpn -> lan` и `qsvpn -> wan`, а `/etc/nftables.d/20-quicssh-punch-vpn.nft`
   включает masquerade для `10.250.0.0/24`, выходящего из `qsvpn0`. После
   ручного копирования файлов один раз запустите uci-defaults и проверьте
   конфигурацию до перезагрузки firewall:

   ```sh
   fw4 print > /tmp/fw4-preview.nft
   nft -c -f /tmp/fw4-preview.nft
   /etc/init.d/firewall reload
   nft list chain inet fw4 qsvpn_masq
   sysctl net.ipv4.ip_forward
   ```

   **Подводные камни:** при смене подсети туннеля обновите исходный CIDR в
   `20-quicssh-punch-vpn.nft`; некорректный nft-файл ломает `firewall reload`;
   init-скрипт выставляет `sysctl net.ipv4.conf.all/default.send_redirects=0`,
   чтобы избежать ICMP redirect между туннельными пирами (в Linux без OpenWrt
   задайте вручную при необходимости).
5. **Проверка и обучение шлюза.** С клиента сначала пропингуйте туннельный IP
   шлюза (`ping -I qsvpn0 10.250.0.1`), затем хост за шлюзом и обратное
   направление. **Подводный камень:** шлюз узнаёт соответствие
   внутренний IP клиента -> UDP endpoint только после первого VPN-пакета от
   клиента; после перезапуска шлюза повторите ping с клиента до проверки
   ответов клиенту/удалённой LAN. `vpn_dropped` может считать случайные
   IPv6 link-local пакеты до настройки IPv6 — это нормально.
6. **Статус и метрики.** Откройте LuCI **Services -> quicssh-punch -> All
   nodes** или запросите метрики (`curl http://127.0.0.1:9090/metrics`).
   Ожидается `mode="vpn"`, `vpn_mode="l3"`, `vpn_enabled=true`, совпадающие
   `vpn_interface`/`vpn_addr`/`vpn_mtu` и растущие `vpn_rx_pkts`/`vpn_tx_pkts`.
   Убедитесь, что SSH-ретрансляция `ssh openwrt-punch` продолжает работать.

**B. Мостовой L2 TAP (Linux/OpenWrt на обоих концах)**

1. **Убедитесь, что L2 действительно нужен.** Предпочитайте L3, если не нужны
   функции Ethernet на одном уровне L2 (DHCP/DNS/avahi/WOL/не-IP протоколы).
   Оба конца должны быть Linux или OpenWrt; macOS и Windows поддерживают
   только L3. Используйте выделенный изолированный мост или VLAN, но не
   WAN-интерфейс; планируйте непересекающиеся подсети/IP и один
   DHCP-сервер/шлюз на broadcast-домен.
2. **Создайте или выберите мост на обоих роутерах.** Для изолированного теста
   (не затрагивает рабочий L3-сервис) создайте временный мост и используйте
   отдельные тестовые порты/имена TAP:

   ```sh
   ip link add brl2 type bridge
   ip link set brl2 mtu 1400
   ip addr add 10.251.0.1/24 dev brl2   # .2/24 на другом роутере
   ip link set brl2 up
   ```

   Для рабочего L2-канала подключайте TAP к мосту изолированной LAN/VLAN; при
   наличии резервных путей включите STP/защиту от петель.
3. **Включите L2 TAP в UCI/LuCI на обоих концах:**

   ```sh
   uci set quicssh-punch.main.mode='vpn'
   uci set quicssh-punch.main.vpn_l2='1'
   uci set quicssh-punch.main.vpn_bridge='brl2'   # или ваш изолированный LAN-мост
   uci delete quicssh-punch.main.vpn_addr         # необязательно при мосте
   uci set quicssh-punch.main.vpn_mtu='1400'
   uci commit quicssh-punch
   /etc/init.d/quicssh-punch restart
   ```

   Проверьте, что `ip -d link show qvtap0` (или `qsvpn0`) показывает
   `master brl2` и `tun type tap`, а лог — `l2=true bridge="brl2"`.
   **Подводные камни:** `vpn_l2` нужно включить на обоих концах; мост площадок
   с одинаковой LAN-подсетью или IP роутера ломает маршрутизацию; в L2 нет
   PMTU discovery, поэтому несовпадающий MTU теряет большие кадры;
   broadcast/multicast/неизвестный unicast рассылается всем изученным пирам и
   может насытить медленный канал. При переводе установленного L3 на мостовой
   TAP удалите `firewall.qsvpn`, `firewall.qsvpn_lan`, `firewall.qsvpn_wan` и
   перезагрузите firewall; правило `qsvpn_masq` не влияет на мостовой трафик.
4. **Проверьте L2-связность.** Пропингуйте IP моста/туннеля в обе стороны
   (`ping -I brl2 -c 5 10.251.0.2` и обратно), проверьте большой пакет
   (`ping -I brl2 -s 1372 -c 3 10.251.0.2` для MTU 1400) и убедитесь, что
   метрики показывают `vpn_mode="l2"`, `vpn_l2=true`, `vpn_bridge="brl2"` и
   растущие счётчики `vpn_rx/tx`. При пропаже кадров используйте `tcpdump` или
   `bridge fdb`.
5. **Бенчмарк и уборка.** Измерьте базовую задержку/пропускную способность
   underlay, затем L2-туннеля, затем overlay (например ZeroTier) с теми же
   адресами, направлением и размерами пакетов; сделайте несколько повторов и
   сообщите медиану, отметив, идёт ли overlay-путь напрямую или через relay.
   Для временного теста остановите тестовый процесс, удалите временный TAP/мост
   (`ip link del`) и убедитесь, что рабочий L3-интерфейс, `vpn_peer` и правила
   firewall не изменились.

### Смена сети и резервный путь

- **Уникальные роли:** задавайте каждому устройству уникальный `-role`, чтобы
  выбор пира и метрики были однозначными. Дубли ролей вызывают предупреждения
  и сгенерированные имена вроде `B-snow`.
- **Смена публичного IP / Wi-Fi:** после переключения сети или смены
  NAT-маппинга перезапустите `quicssh-punch`, чтобы он заново выучил
  STUN/rendezvous-состояние, затем отправьте пакет с клиента первым. Старые
  NAT-маппинги и анонсы могут некоторое время оставаться в кэше.
- **Недоступный rendezvous:** если `ntfy.sh` не отвечает из локальной сети
  (`rv get: context deadline exceeded` в логе), поднимите доступный
  ntfy-совместимый сервер и укажите `-rendezvous <url>` на обоих концах или
  используйте статического пира.
- **Статический резерв:** `-peer <ip:port>` отключает rendezvous и направляет
  SSH-ретрансляцию/VPN напрямую на этот адрес. Адрес шлюза в ZeroTier/
  WireGuard/LAN работает, когда публичный путь заблокирован или punching не
  проходит (адрес и UDP-порт должны быть достижимы с клиента). Уберите
  `-peer`, чтобы вернуться к режиму rendezvous.
- **Проверка живости:** в `/metrics` или LuCI **All nodes** следите за `peer`,
  `last_peer_packet`, `using_relay` и `vpn_rx_pkts`/`vpn_tx_pkts`. Повторяющиеся
  предупреждения `no packets from peer ...` означают, что сломан путь, а не
  SSH. Если сеть вообще не пропускает UDP punching, держите стабильный
  overlay/relay как резерв, а не полагайтесь только на публичный rendezvous.

### Безопасность и производительность

Шифрование — AES-256-GCM с ключом из `-secret`, случайным nonce и тегом
аутентификации (33 байта служебных данных на пакет). `-vpn-plain` убирает AEAD
и оставляет 5-байтовый заголовок (экономия 28 байт на пакет и CPU). Это заметно
только на слабых CPU или перегруженном канале; на обычном оборудовании разница
в RTT/пинге пренебрежимо мала, а незашифрованный режим неаутентифицирован и
небезопасен. Оставляйте шифрование на недоверенных сетях. `-vpn-mtu` по
умолчанию 1280; значение около 1400 помещается в путь с MTU 1500 с учётом
инкапсуляции и уменьшает число пакетов, большие значения приводят к
фрагментации и потерям. `-vpn-tun` задаёт имя интерфейса в Linux/Windows
(по умолчанию `qsvpn0`). В L2-режиме учитывайте дополнительные 14 байт
Ethernet-заголовка и широковещательный/мультикаст-трафик.

### Преимущества

- Полноценный L3 IPv4-туннель поверх уже пробитого UDP-сокета, плюс
  необязательный L2 TAP (Ethernet/широковещательный/multicast-мост) в
  Linux/OpenWrt: не нужны отдельный порт, демон или аккаунт, SSH-ретрансляция
  работает одновременно.
- Использует существующий NAT traversal; работает как шлюз или клиент за
  NAT/CGNAT, когда UDP punching успешен, и шлюз может пересылать клиентов в
  свою LAN/ZeroTier/WAN.
- Аутентифицированное шифрование AES-256-GCM на ключе из `-secret`;
  `-vpn-plain` — опционально для слабых CPU или насыщенного канала (небезопасно).
- Один бинарник только на stdlib; простая кросс-компиляция под роутеры,
  ноутбуки, macOS/Windows; небольшой размер.
- Выборочная маршрутизация по CIDR; на OpenWrt пакет автоматически настраивает
  зону firewall, forwarding и masquerade и предоставляет настройки UCI/LuCI.

### Недостатки и ограничения

- В L3-режиме только IPv4-адреса и маршруты туннеля: нет IPv6-адресации
  туннеля, DHCP/DNS push и автоматического распространения маршрутов. L2 TAP
  требует Linux/OpenWrt на обоих концах; macOS и Windows поддерживают только L3.
- L2-мост объединяет broadcast-домены и рассылает broadcast/multicast/неизвестный
  unicast изученным пирам; планируйте непересекающиеся подсети и избегайте
  петель. Ethernet-заголовок добавляет 14 байт накладных расходов на пакет.
- Статический общий ключ: все устройства в топике используют одно `-secret`;
  нет ключей на устройство, forward secrecy и защиты от replay (для отзыва
  доступа смените `-secret` и топик). `-vpn-plain` неаутентифицирован и небезопасен.
- Нужны root/администратор/`CAP_NET_ADMIN` и устройство TUN/TAP; firewall, NAT
  и сохранение маршрутов вне пакета OpenWrt настраиваются вручную.
- Клиент должен сначала отправить трафик, чтобы шлюз узнал его внутренний IP;
  автообнаружения пиров нет. В Linux `-vpn-routes` использует `ip route
  replace`, перезаписывая существующий маршрут с тем же префиксом. Нет PMTU
  discovery; MTU по умолчанию 1280.
- Пропускная способность ограничена одним user-space путём UDP/TUN и общим
  сокетом. Всё равно нужен достижимый UDP-путь (или `-vpn-peer`); symmetric NAT
  и заблокированный UDP могут помешать подключению.
- Штатный Docker-образ — distroless, non-root, без `iproute2`, поэтому для VPN
  нужен свой образ.

### Сравнение платформ

| Платформа | Преимущества | Недостатки / ограничения |
| --- | --- | --- |
| Linux | Нативные TUN и TAP через `/dev/net/tun`; systemd может сохранять `User=` с `AmbientCapabilities=CAP_NET_ADMIN`; шлюз или клиент; L2 TAP можно подключить к мосту. | Нужны `/dev/net/tun`, root/`CAP_NET_ADMIN`, `ip` из iproute2; firewall/NAT/маршруты вручную; `ip route replace` перезаписывает маршруты с тем же префиксом. |
| OpenWrt | Пакетная интеграция UCI/LuCI, VPN включён по умолчанию; автоматически зона `qsvpn`, forwarding в lan/wan и nftables masquerade; L2 TAP-мост (`vpn_l2`, `vpn_bridge`); init отключает IPv4 `send_redirects` для same-subnet трафика. | CI `.apk` только для `qualcommax/ipq807x` aarch64 (для других целей соберите SDK); нужен fw4/nftables; при смене подсети туннеля правьте `20-quicssh-punch-vpn.nft` и перезагружайте firewall; при переходе на мостовой L2 нужно вручную удалить L3-зону `qsvpn`. |
| macOS | Встроенный `utun` через kernel control socket, без сторонних драйверов; шлюз или клиент. | Только L3 (нет L2 TAP); нужен root (`utun`); `-vpn-tun` игнорируется (ядро выбирает `utunN`); используются `ifconfig`/`route`; firewall/NAT вручную; `route add` падает, если префикс уже есть. |
| Windows | Wintun user-space адаптер без установки драйвера; шлюз или клиент через NSSM/Task Scheduler. | Только L3 (нет L2 TAP); нужно скачать `wintun.dll` и положить рядом с `quicssh-punch.exe` или в `PATH`; нужны права администратора/LocalSystem; `-vpn-tun` задаёт имя адаптера; используется `netsh` (MTU best-effort); firewall/NAT вручную. |
| Docker | Один образ для linux/amd64 и linux/arm64; изоляция; `--network host` использует NAT-маппинг хоста. | VPN требует `--network host --device /dev/net/tun --cap-add NET_ADMIN`, root и `iproute2`; штатный distroless-образ без `ip` и non-root, нужен свой образ; host networking/TUN только для Linux; для L2-моста нужен свой мост в namespace контейнера/хоста. |
| Другие ОС (FreeBSD и т.п.) | SSH-ретрансляция собирается и работает. | VPN-backend — заглушка; `-vpn` завершается с «VPN mode is not supported on this platform». |

### Особенности Windows и macOS

- macOS: для `utun` нужен root; примеры launchd ниже запускаются от root.
  Поддерживается только L3 (L2 TAP недоступен). Добавьте `-vpn -vpn-addr
  10.250.0.2/24` (и при необходимости `-vpn-routes`) в `ProgramArguments`.
- Windows: скачайте `wintun.dll` с <https://www.wintun.net/> и положите рядом с
  `quicssh-punch.exe` (или в `PATH`). Запускайте от администратора (служба NSSM
  по умолчанию работает как LocalSystem). Поддерживается только L3 (L2 TAP
  недоступен). Добавьте `-vpn -vpn-addr 10.250.0.2/24` в `AppParameters`.

## 5. Развертывание в Docker

Используйте опубликованный образ или соберите свой:

```sh
docker run -d --network host ghcr.io/shafiev/quicssh-punch:latest \
  -port 44433 -role B -topic punch-XXXX
```

Используйте `--network host` на Linux, чтобы punch использовал NAT-маппинг хоста.

Серверная сторона в Docker:

```sh
docker run -d --network host ghcr.io/shafiev/quicssh-punch:latest \
  -port 44433 -role A -topic punch-XXXX -target 10.144.1.1:4433
```

Опубликованный образ — distroless и запускается non-root без `iproute2`,
поэтому VPN-режим (`-vpn`) в штатном образе недоступен; SSH-ретрансляция
работает. Для VPN в контейнере соберите свой Linux-образ с `iproute2`, запуском
от root, `--network host`, `--device /dev/net/tun` и `--cap-add NET_ADMIN`;
настройте firewall/NAT/маршруты как на обычном Linux-хосте. Host networking и
проброс TUN/TAP поддерживаются только в Linux; для L2-моста нужен свой мост в
namespace хоста/контейнера.

## 6. Полезные флаги

- `-port`: фиксированный UDP-порт (обязательно).
- `-role`: имя роли, например `A` или `B` (обязательно).
- `-topic`: rendezvous-топик на ntfy-сервере.
- `-rendezvous`: базовый URL ntfy-сервера для rendezvous (по умолчанию `https://ntfy.sh`; подходит любой ntfy-совместимый сервер).
- `-target`: локальный `host:port` для релея (server mode).
- `-peer`: статический адрес пира (тестирование, без rendezvous).
- `-stun` / `-stun2`: STUN-серверы через запятую для обнаружения endpoint и определения типа NAT с автоматическим переключением; пусто — встроенные публичные списки, свои host:port переопределяют их (см. README "Alternative STUN servers").
- `-relay`: резервный relay-адрес на случай, если прямой punch зависнет.
- `-secret`: общий секрет для авторизации rendezvous, обфускации punch и шифрования VPN.
- `-metrics`: HTTP-адрес для health/metrics в формате JSON.
- `-vpn`: включить L3 TUN-туннель вместе с SSH-ретрансляцией.
- `-vpn-addr`: IPv4-адрес/CIDR TUN/TAP-интерфейса, уникальный для каждого устройства (например `10.250.0.2/24`; необязателен при `-vpn-l2 -vpn-bridge`).
- `-vpn-routes`: CIDR-сети через запятую для маршрутизации в туннель.
- `-vpn-peer`: необязательный IP:port шлюза для исходящих VPN-кадров, если пробитый endpoint недоступен (задаётся на клиенте; обычно пусто).
- `-vpn-l2`: режим L2 TAP в Linux/OpenWrt (кадры Ethernet вместо L3 IP; включается на обоих концах).
- `-vpn-bridge`: необязательный существующий мост Linux/OpenWrt для подключения L2 TAP (например `br-lan`).
- `-vpn-tun`: имя TUN/TAP-интерфейса в Linux/Windows (по умолчанию `qsvpn0`; в macOS — `utunN`).
- `-vpn-mtu`: MTU TUN/TAP (по умолчанию 1280).
- `-vpn-plain`: отключить шифрование VPN для меньших накладных расходов (небезопасно).

Пример с секретом и метриками:

```sh
quicssh-punch -port 44433 -role A -topic punch-XXXX \
  -target 10.144.1.1:4433 -secret 'shared-secret' -metrics 127.0.0.1:9090
```

## 6a. Развертывание на macOS (launchd)

Сборка для macOS:

```sh
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o quicssh-punch-macos-arm64 .
# или для Intel Mac:
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o quicssh-punch-macos-amd64 .
```

Установка бинарника:

```sh
sudo cp quicssh-punch-macos-arm64 /usr/local/bin/quicssh-punch
sudo chmod 755 /usr/local/bin/quicssh-punch
```

Создайте `/Library/LaunchDaemons/com.shafiev.quicssh-punch.plist`:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN"
  "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>com.shafiev.quicssh-punch</string>
    <key>ProgramArguments</key>
    <array>
        <string>/usr/local/bin/quicssh-punch</string>
        <string>-port</string>
        <string>44433</string>
        <string>-role</string>
        <string>B</string>
        <string>-topic</string>
        <string>punch-XXXX</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>KeepAlive</key>
    <true/>
    <key>StandardOutPath</key>
    <string>/var/log/quicssh-punch.log</string>
    <key>StandardErrorPath</key>
    <string>/var/log/quicssh-punch.err</string>
</dict>
</plist>
```

Права доступа и загрузка:

```sh
sudo chown root:wheel /Library/LaunchDaemons/com.shafiev.quicssh-punch.plist
sudo chmod 644 /Library/LaunchDaemons/com.shafiev.quicssh-punch.plist
sudo launchctl bootstrap system /Library/LaunchDaemons/com.shafiev.quicssh-punch.plist
sudo launchctl kickstart -k system/com.shafiev.quicssh-punch
```

Для серверной стороны выполните те же шаги, но с `-role A -target 10.144.1.1:4433`.

## 6b. Развертывание на Windows

Сборка для Windows:

```powershell
$env:GOOS="windows"
$env:GOARCH="amd64"
go build -trimpath -ldflags "-s -w" -o quicssh-punch.exe .
```

`quicssh-punch` — обычное foreground-приложение, поэтому на Windows удобнее запускать его как сервис через **NSSM** (Non-Sucking Service Manager).

Установка NSSM (пример через Chocolatey):

```powershell
choco install nssm -y
```

Установка и запуск сервиса:

```powershell
nssm install quicssh-punch C:\tools\quicssh-punch.exe
nssm set quicssh-punch AppDirectory C:\tools
nssm set quicssh-punch DisplayName "quicssh-punch"
nssm set quicssh-punch Description "quicssh UDP hole-punch relay"
nssm set quicssh-punch Start SERVICE_AUTO_START
nssm set quicssh-punch AppParameters "-port 44433 -role B -topic punch-XXXX"
nssm start quicssh-punch
```

Серверная сторона:

```powershell
nssm set quicssh-punch AppParameters "-port 44433 -role A -topic punch-XXXX -target 10.144.1.1:4433"
nssm restart quicssh-punch
```

Альтернатива без NSSM — запуск в терминале/PowerShell или через Windows Task Scheduler при загрузке. `sc.exe create` не рекомендуется, так как бинарник не является нативным сервисом Windows.

## 7. Проверка

Проверка сервиса (Linux):

```sh
systemctl status quicssh-punch
```

Проверка на OpenWrt:

```sh
/etc/init.d/quicssh-punch status
logread | tail -20
```

Тест SSH:

```sh
ssh -v openwrt-punch 'echo ok'
```

Метрики (если включены):

```sh
curl http://127.0.0.1:9090/metrics
```

## 8. Шаги отладки

1. Проверьте процесс и состояние сервиса:

```sh
ps | grep quicssh-punch
systemctl status quicssh-punch          # Linux
/etc/init.d/quicssh-punch status       # OpenWrt
```

2. Просмотрите логи:

```sh
journalctl -u quicssh-punch -f          # Linux
logread -f | grep quicssh-punch         # OpenWrt
```

3. Проверьте, прослушивается ли UDP-порт:

```sh
ss -lun | grep 44433
netstat -lun | grep 44433
```

4. Проверьте, что endpoint определяется через STUN (в логах должна быть строка `public endpoint ...`).

5. Проверьте rendezvous-трафик:

```sh
curl -s "https://ntfy.sh/<topic>/raw?poll=1&since=10m"
```

6. Захватите пакеты на порту punch:

```sh
tcpdump -ni any udp port 44433
```

7. Проверьте SSH в подробном режиме:

```sh
ssh -vvv openwrt-punch 'echo ok'
```

8. Проверьте метрики, если включены:

```sh
curl -s http://127.0.0.1:9090/metrics | jq .
```

9. Для OpenWrt проверьте конфигурацию UCI:

```sh
uci show quicssh-punch
```

## 9. Устранение неполадок

- **Соединение не устанавливается в течение 2 минут**: NAT может быть симметричным; используйте `-relay` или публичный IP-адрес.
- **429 rate limited**: сработал лимит ntfy.sh; уменьшите трафик, увеличьте интервал heartbeat, не перезапускайте слишком часто.
- **Permission denied при запуске бинарника**: проверьте права на исполнение (`chmod 755`).
- **Text file busy**: остановите сервис перед заменой бинарника.
- **Неверная архитектура**: проверьте `uname -m` и пересоберите под нужный `GOARCH`.
- **Топик утек**: используйте `-secret` и новый топик.

## 10. Обновление

1. Соберите новый бинарник.
2. Остановите сервис.
3. Замените бинарник.
4. Запустите сервис.
5. Проверьте SSH и логи.
