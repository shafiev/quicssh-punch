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

## 6. Полезные флаги

- `-port`: фиксированный UDP-порт (обязательно).
- `-role`: имя роли, например `A` или `B` (обязательно).
- `-topic`: rendezvous-топик на ntfy-сервере.
- `-rendezvous`: базовый URL ntfy-сервера для rendezvous (по умолчанию `https://ntfy.sh`; подходит любой ntfy-совместимый сервер).
- `-target`: локальный `host:port` для релея (server mode).
- `-peer`: статический адрес пира (тестирование, без rendezvous).
- `-stun` / `-stun2`: STUN-серверы через запятую для обнаружения endpoint и определения типа NAT с автоматическим переключением; пусто — встроенные публичные списки, свои host:port переопределяют их (см. README "Alternative STUN servers").
- `-relay`: резервный relay-адрес на случай, если прямой punch зависнет.
- `-secret`: общий секрет для авторизации rendezvous и обфускации punch.
- `-metrics`: HTTP-адрес для health/metrics в формате JSON.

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
