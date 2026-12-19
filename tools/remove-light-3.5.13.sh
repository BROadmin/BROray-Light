#!/bin/sh
# BROray-Light Go 3.5.13, standard Entware paths only.
set -eu
umask 077
PATH=/opt/bin:/opt/sbin:/bin:/sbin:/usr/bin:/usr/sbin
export PATH
root=/opt/broray-light
tmp=/tmp/broray-light
run=$tmp/run
service=/opt/etc/init.d/S24broray-light
version=$root/.light-go-version
web=$root/state/keenetic-web-access.json
init_sha=ba69ffa7b35d7f47de6c5d80be21e98b12ca5c68cc683b41cd61b72d38d50543

fail() { printf '%s\n' "$*" >&2; exit 1; }
exists() { [ -e "$1" ] || [ -L "$1" ]; }
confirm() {
    printf 'Введите %s и нажмите Enter для продолжения: ' "$1"
    IFS= read -r answer && [ "$answer" = "$1" ] || fail 'Удаление отменено.'
}

# Check directory ownership and permissions using BusyBox stat.
trusted_dir() (
    [ -d "$1" ] && [ ! -L "$1" ] && cd -P "$1" || exit 1
    fields=$(stat -t .) || exit 1
    set -f
    set -- $fields
    [ "$#" -ge 5 ] && [ "$5" = 0 ] && [ "$((0x$4 & 022))" = 0 ]
)

check_install() {
    for d in /opt/etc/init.d "$root" "$root/bin"; do
        trusted_dir "$d" || fail "Нет штатного каталога или небезопасные права: $d"
    done
    for f in "$service" "$version" "$root/bin/broray-light"; do
        [ -f "$f" ] && [ ! -L "$f" ] || fail "Нет штатного файла: $f"
    done
    [ "$(cat "$version")" = 3.5.13 ] || fail 'Только для BROray-Light Go 3.5.13.'
    printf '%s  %s\n' "$init_sha" "$service" | sha256sum -c - >/dev/null ||
        fail 'Служба отличается от штатной. Удаление запрещено.'
    if exists /opt/etc/init.d/S23broray-light-updater || exists "$root/current" ||
       exists "$root/bin/broray-lightd"; then
        fail 'Обнаружена прежняя пакетная версия Light.'
    fi
    if exists "$root/.light-go-install" || exists "$root/.light-go-install.json"; then
        fail 'Сначала завершите установку или восстановление Light.'
    fi
}

check_mounts() {
    real_root=$(readlink -f "$root") || fail 'Не удалось определить путь Light.'
    real_tmp=$(readlink -f "$tmp") || fail 'Не удалось определить временный путь.'
    real_init=$(readlink -f "$service") || fail 'Не удалось определить путь службы.'
    case "$real_root$real_tmp$real_init" in *[[:space:]\\]*) fail 'Нестандартные пути установки.' ;; esac
    awk -v r="$real_root" -v t="$real_tmp" -v s="$real_init" '
        $5 == s || $5 == r || $5 == t || index($5,r "/")==1 || index($5,t "/")==1 { bad=1 }
        END { exit (NR == 0 || bad) }
    ' /proc/self/mountinfo || fail 'Проверьте точки монтирования внутри Light.'
}

# Visit only known files. Never follow links or recursively delete a tree.
files() {
    for d in "$root" "$tmp" "$root/bin" "$root/state" "$root/runtime" "$root/runtime/xray" "$run"; do
        exists "$d" || continue
        trusted_dir "$d" || fail "Небезопасный каталог: $d"
        for f in "$d"/* "$d"/.[!.]* "$d"/..?*; do
            exists "$f" || continue
            [ ! -L "$f" ] || fail "Обнаружена ссылка: $f"
            case "$f" in
                "$root/bin"|"$root/state"|"$root/runtime"|"$root/runtime/xray"|"$run")
                    [ -d "$f" ] || fail "Ожидался каталог: $f"
                    continue ;;
                "$root/state/keenetic-interface.json")
                    fail 'Сначала отключите интерфейс Keenetic в Light и завершите очистку.' ;;
                "$root/state/light.json")
                    [ -f "$f" ] && awk '
                        /"manageInterface"[[:space:]]*:[[:space:]]*false/ { off=1 }
                        /"(manageInterface|interfaceCleanupPending)"[[:space:]]*:[[:space:]]*true/ { pending=1 }
                        END { exit (!off || pending) }
                    ' "$f" || fail 'Проверьте состояние интерфейса Keenetic в Light.' ;;
                "$root"/.light-go-install-statistics-*.json)
                    key=${f##*/.light-go-install-statistics-}
                    key=${key%.json}
                    case "$key" in *[!0-9a-f]*) fail "Неизвестный файл: $f" ;; esac
                    [ "${#key}" = 32 ] || fail "Неизвестный файл: $f" ;;
                "$run"/xray-*.json)
                    key=${f##*/xray-}
                    case "${key%.json}" in ''|*[!0-9]*) fail "Неизвестный файл: $f" ;; esac ;;
                "$version"|"$root/bin/broray-light"|"$web"|"$root/runtime/xray/xray"|\
                "$root/.light-go-install-statistics-disabled"|"$run/daemon.log"|\
                "$run/daemon.pid"|"$run/daemon.lock"|"$run/install.lock"|"$run/update.log") ;;
                "$run/control.sock")
                    [ -S "$f" ] || fail 'Неизвестный объект control.sock.'
                    if [ "$1" = remove ]; then rm -f "$f" || fail "Не удалось удалить $f"; fi
                    continue ;;
                *) fail "Неизвестный файл или незавершённая операция: $f" ;;
            esac
            [ -f "$f" ] || fail "Неожиданный тип файла: $f"
            if [ "$1" = remove ]; then rm -f "$f" || fail "Не удалось удалить $f"; fi
        done
    done
}

check_stopped() {
    readlink /proc/self/exe >/dev/null || fail 'Недоступна проверка процессов.'
    for p in /proc/[0-9]*/exe; do
        exe=$(readlink "$p" 2>/dev/null) || continue
        case "$exe" in
            "$real_root"/*|"$real_tmp"/*) fail 'Процесс Light или его Xray ещё работает. Файлы сохранены.' ;;
        esac
    done
}

[ "$(id -u)" = 0 ] || fail 'Откройте терминал Entware от root.'
command -v flock >/dev/null || fail 'Нужен flock. Выполните opkg update && opkg install flock'
if ! exists "$root" && ! exists "$service" && ! exists "$tmp"; then
    printf '%s\n' 'Стандартная установка BROray-Light не найдена.'
    exit 0
fi
check_install
files check
printf '%s\n' 'Будут удалены BROray-Light 3.5.13, его Xray, настройки, серверы, подписки и журналы.' \
    'Сохраните нужные данные и переведите устройства на другое подключение.'
confirm DELETE
for d in "$tmp" "$run"; do
    if ! exists "$d"; then mkdir "$d" || fail "Не удалось создать $d"; fi
    trusted_dir "$d" || fail "Небезопасный каталог: $d"
done
check_mounts
files check
exec 8>>"$run/install.lock"
flock -n 8 || fail 'Идёт установка или обновление. Повторите позже.'
check_install
"$service" stop || fail 'Не удалось остановить службу. Файлы сохранены.'
exec 9>>"$run/daemon.lock"
flock -n 9 || fail 'Служба Light ещё работает.'
check_stopped
if exists "$web"; then
    printf '%s\n' 'Служба остановлена. В настройках KeenDNS/CrazeDNS проверьте публикацию brolight.' \
        'Удалите только правило Light для локального адреса роутера на порту 8080 и сохраните изменения.' \
        'Если принадлежность правила неясна, прервите удаление.'
    confirm DONE
fi
check_install
check_mounts
check_stopped
files check
rm "$service" || fail 'Не удалось убрать автозапуск.'
files remove
for d in "$root/runtime/xray" "$root/runtime" "$root/state" "$root/bin" "$root" "$run" "$tmp"; do
    if exists "$d"; then rmdir "$d" || fail "Каталог не удалён: $d"; fi
done
printf '%s\n' 'BROray-Light 3.5.13 удалён. Проверьте подключения устройств и отсутствие публикации Light в панели роутера.'
