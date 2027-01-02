# #303. Восстановление сети после остановки TUN

Только эксперимент Linux/amd64. Crown здесь — тестовый адаптер. Патч не предназначен для установки в основной клиент.

## Отдельная копия в Docker

Подготовьте отдельную чистую копию Git-дерева с каталогом `experiments/desktop-303` и окончаниями строк LF. Выполняйте блок Bash из корня этой копии в Docker без сети, с 2 CPU и 3 ГиБ памяти. Применяйте патч только в этой копии. После применения патча и до генерации файлов сравните SHA-256 описи `core` с эталоном в команде `test` ниже. При несовпадении остановитесь.

Заранее подготовьте Go 1.27.5, кэш модулей, исходники sing-box для штатных патчей, protoc и плагины Go.

```bash
set -euo pipefail
root=$(git rev-parse --show-toplevel)
test "$(pwd -P)" = "$root"
e=experiments/desktop-303
git -c core.autocrlf=false apply --check "$e/owner.patch"
git -c core.autocrlf=false apply "$e/owner.patch"
sha256sum -c "$e/added.sha256"
test "$(find core -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum | sha256sum | cut -d' ' -f1)" = 5332f41b3f2210faef6e661916f8d275b685fc623756861ff3de50f77f4ce5cc
mkdir payload
out="$PWD/payload"
cp "$e"/{inside.sh,lab.py,launch.sh,observer.py,setup.py,config.json} "$out/"
cd core
export GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOMAXPROCS=2 GOMEMLIMIT=1450MiB
export GOENV=off GOTELEMETRY=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOVCS='*:off' GOFLAGS=''
unset CROWN_TELEMETRY_URL CROWN_TELEMETRY_DOMAINS CROWN_TELEMETRY_KEYS
bash ../core-patches/apply.sh
(cd gen && protoc -I . --go_out=. --go-grpc_out=. libcore.proto)
export GOWORK="$PWD/go.work"
flags=(-trimpath -buildvcs=false -mod=readonly -p=2)
tags=with_clash_api,with_quic,with_wireguard,with_utls,with_dhcp,with_tailscale,with_openvpn,with_openconnect,with_ikev2,badlinkname,tfogo_checklinkname0,crown_vm
version=$(go list -mod=readonly -m -f '{{.Version}}' github.com/sagernet/sing-box)
ld="-X 'github.com/sagernet/sing-box/constant.Version=$version' -X 'runtime.godebugDefault=multipathtcp=0,tlsdemote256ecc=0' -checklinkname=0"
go build "${flags[@]}" -tags "$tags" -ldflags "-w -s $ld" -o "$out/ThroneCore" .
go test -c -vet=off "${flags[@]}" -tags "$tags" -ldflags "$ld" -o "$out/Crown" ./crown/desktop
go test -c -vet=off "${flags[@]}" -tags "$tags" -ldflags "$ld" -o ../owner.test ./internal/tunrestore
cd "$out"
sha256sum inside.sh lab.py launch.sh observer.py setup.py Crown ThroneCore config.json > SHA256SUMS
sha256sum -c SHA256SUMS
```

Перенесите только восемь файлов в указанном порядке описи и саму SHA256SUMS (LF, два пробела, имена без префикса). Оставьте owner.test вне payload. Сверьте хеш самой описи с исходным перед запуском.

## Только одноразовая linux-vm в device-farm

Возьмите свободную x86_64 ВМ со штатным непривилегированным пользователем `farm`, доступным `sudo -n`, Bash, GNU coreutils, util-linux, Python 3 с pidfd, iproute2, nftables, libcap.so.2 и /dev/net/tun.

Сначала выполните `farm-net-check` в гостевой системе одноразовой `linux-vm`. Продолжайте только при результате 27/27. В закрытой папке payload выполните `sha256sum -c SHA256SUMS && bash launch.sh`. При нехватке прав или зависимостей остановитесь. Не меняйте разрешения, проверку родителя и параметры запуска.

Каждый этап требует отдельных net/mount/PID namespaces, сначала только lo, пустых таблиц маршрутов IPv4/IPv6, выключенной пересылки и отсутствия внешней сети. Используйте только синтетический peer и config.json. В chroot на tmpfs Crown работает без активных capabilities. Только временная копия ThroneCore получает пять прав из setup.py. После каждого этапа сверяйте интерфейсы, адреса, маршруты, правила и resolv.conf внешней ВМ. При ошибке прекратите проверку. Всегда освобождайте ВМ с уничтожением состояния.

До подключения проверяйте TCP, UDP и DNS по обоим транспортам через peer, при активном TUN — ответы core и рост счётчиков TUN хотя бы для одной пробы.

В каждом сценарии проверяйте `connected` (поколение 2) и наличие журнала. Адаптер использует `connection.Manager`, `protectedJournal` поверх `FileJournal` и при явном восстановлении — `finishRestore`. Запуск ядра и наблюдателя выполняют тестовые адаптеры. Опыт ограничен одной конфигурацией TUN, одним подключением и одним процессом ядра IPC. Повторное подключение и запуск через клиент не проверяются.

- **A** — штатный Stop возвращает `ok=true`. Сеть совпадает с исходной ещё до закрытия IPC. После закрытия менеджер переходит в `idle`, журнал остаётся до RESTORE. Ответ RESTORED, журнал удалён.
- **B** — после SIGKILL ядра менеджер переходит в `failed` в том же поколении. Зафиксируйте остаточные правила, отказ TCP и тайм-ауты DNS при работающем UDP. Перед явным RESTORE менеджер в `idle`, журнал на месте. Ответ RESTORED, журнал удалён.
- **C** — после SIGKILL ядра завершите Crown через SIGKILL. Наблюдатель восстанавливает сеть по EOF без команды RESTORE и выходит с кодом 0. Удаление журнала в этом сценарии не проверялось.
- **F** — до SIGKILL ядра замените метку правила 9001 с 0x2023 на 0x303. Менеджер проходит через `failed` в `idle`. Ответ REFUSED без записи в сеть. Снимок непосредственно до и после отказа совпадает, результаты проб не меняются. Журнал сохранён, следующий запуск заблокирован.

Для A/B/C сравните конечный снимок и четыре пробы с исходными. До успешного BIND обрыв не разрешает очистку. После BIND нужны подтверждённое завершение ядра и проверка принадлежности ресурсов. Смена сети или потеря событий может привести к отказу. При потере самого наблюдателя автоматическое восстановление не гарантировано.
