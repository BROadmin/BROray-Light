#!/bin/sh
# Disposable offline Linux guest only. Needs an unused /bin/ndmc and port 8080.
set -eu
[ "$#" = 3 ]
old=$1 new=$2 core=$3
[ "$("$old" version)" = 'BROray-Light 3.5.10' ]
[ "$("$new" version)" = 'BROray-Light 3.5.13' ]
test ! -e /bin/ndmc && test ! -L /bin/ndmc || exit 1
base=$(mktemp -d /tmp/light-upgrade.XXXXXX)
root=$base/broray-light run=$base/run init=$base/init
service=$init/S24broray-light
bin=$root/bin/broray-light
ip address add 192.168.247.1/32 dev lo
trap '[ ! -x "$service" ] || "$service" stop; ip address del 192.168.247.1/32 dev lo; rm -f /bin/ndmc' EXIT
cat >/bin/ndmc <<'SH'
#!/bin/sh
case "$2" in
  'show interface Bridge0') printf 'type: Bridge\naddress: 192.168.247.1\n' ;;
  'show ndns') echo 'state: disconnected' ;;
  *) exit 1 ;;
esac
SH
chmod 0755 /bin/ndmc
install_local() {
    "$1" install --root "$root" --run "$run" --init-dir "$init" --sha256 "$2" --no-install-statistics
}
ready() {
    "$service" status
    [ "$(cat "$root/.light-go-version")" = "$1" ]
    "$bin" ready --root "$root" --run "$run" --version "$1"
    test ! -e "$root/.light-go-install.json"
    test ! -e "$root/.light-go-install"
}
oldsha=$(sha256sum "$old" | cut -d ' ' -f1)
newsha=$(sha256sum "$new" | cut -d ' ' -f1)
mkdir -p "$root/state" "$root/runtime/xray"
cp "$core" "$root/runtime/xray/xray"
cat >"$root/state/light.json" <<'JSON'
{"schema":1,"servers":[{"manual":true,"renamed":true,"profile":{"name":"My node","id":"srv-local","protocol":"vless","address":"node.example","port":443,"security":"none","network":"raw","uuid":"11111111-1111-4111-8111-111111111111"}},{"sources":["sub-one"],"excluded":true,"profile":{"id":"srv-remote","protocol":"trojan","address":"remote.example","name":"Remote","port":443,"network":"ws","security":"tls","password":"fixture"}}],"subscriptions":[{"id":"sub-one","name":"List","url":"https://feed.example/list","refreshMinutes":0}],"active":"","manageInterface":false,"failover":{"enabled":true,"threshold":4,"cooldownSeconds":75}}
JSON
sha256sum "$root/state/light.json" "$root/runtime/xray/xray" >"$base/sums"
install_local "$old" "$oldsha"
ready 3.5.10
if install_local "$new" "$oldsha" >"$base/bad" 2>&1; then exit 1; fi
grep -q "SHA-256 mismatch" "$base/bad"
ready 3.5.10
install_local "$new" "$newsha"
ready 3.5.13
cmp "$new" "$bin"
# Allow replacing a local, unpublished build with the same version.
install_local "$new" "$newsha"
ready 3.5.13
cmp "$new" "$bin"
if install_local "$old" "$oldsha" >"$base/down" 2>&1; then exit 1; fi
grep -q 'refusing to downgrade' "$base/down"
ready 3.5.13
"$service" restart
for i in $(seq 1 25); do
    "$bin" ready --root "$root" --run "$run" --version 3.5.13 2>/dev/null && break
    sleep 1
done
ready 3.5.13
sha256sum -c "$base/sums"
echo "PASS 3.5.10 -> 3.5.13, same-version reinstall, wrong digest, downgrade refusal, restart and preservation"
