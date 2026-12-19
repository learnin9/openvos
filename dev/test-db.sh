#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
bash dev/test.sh build
docker build -f dev/db.Dockerfile -t openvos-db:trixie dev
docker run --rm -i --network none --tmpfs /var/lib/mysql \
    -v "$PWD/database:/database:ro" -v "$PWD/dev:/devtools:ro" \
    openvos-db:trixie bash -seu <<'TEST'
set -o pipefail
install -d -o nobody /run/mysqld
mariadb-install-db --no-defaults --datadir=/var/lib/mysql --user=nobody --skip-test-db > /tmp/install.log 2>&1 ||
    { cat /tmp/install.log; exit 1; }
mariadbd --no-defaults --datadir=/var/lib/mysql --user=nobody --bind-address=127.0.0.1 \
    --socket=/run/mysqld/mysqld.sock --pid-file=/run/mysqld/server.pid 2>/tmp/mariadb.log &
pid=$!
trap 'kill "$pid" 2>/dev/null || true' EXIT
for _ in {1..100}; do
    if mariadb-admin ping --silent 2>/dev/null; then break; fi
    sleep 0.1
done
mariadb-admin ping --silent || { cat /tmp/mariadb.log; exit 1; }

bash /database/init.sh check
if bash /database/init.sh ensure </dev/null >/tmp/no-tty.log 2>&1; then exit 1; fi
grep -q '交互式终端' /tmp/no-tty.log
python3 -B /devtools/db-password.py
bash /database/init.sh ensure
if bash /database/init.sh init >/tmp/retry.log 2>&1; then exit 1; fi
grep -q '发现已有数据库或账号' /tmp/retry.log
secrets=(/root/openvos-db.*)
sip=(mariadb --defaults-file="$secrets/opensips.cnf" -BN)
app=(mariadb --defaults-file="$secrets/openvos.cnf" -BN)
[[ $(stat -c %a "$secrets") == 700 ]]
[[ $(stat -c %a "$secrets/opensips.cnf") == 600 && $(stat -c %a "$secrets/openvos.cnf") == 600 ]]
[[ $("${sip[@]}" -e 'SELECT COUNT(*) FROM opensips.version') == 12 ]]
[[ $("${app[@]}" -e 'SELECT COUNT(*) FROM openvos.accounts') == 0 ]]

expect_error() {
    local code=$1
    shift
    if "$@" 2>/tmp/error.log; then echo "预期 SQL 失败却成功"; exit 1; fi
    grep -q "ERROR $code " /tmp/error.log || { cat /tmp/error.log; exit 1; }
}

"${app[@]}" openvos <<'SQL'
INSERT INTO accounts (code, name, billing_mode) VALUES ('A','甲','prepaid'), ('B','乙','postpaid');
INSERT INTO extensions (account_id, username, domain) VALUES (1,'1001','example.test');
INSERT INTO trunks (code,kind,account_id,source_ip,source_port,source_proto,gateway_ip,gateway_port,gateway_proto)
VALUES ('A','carrier',NULL,'192.0.2.1',5060,'udp','192.0.2.1',5060,'udp'),
       ('B','customer',1,'192.0.2.2',5060,'udp','192.0.2.2',5060,'udp');
INSERT INTO inbound_routes (source_trunk_id,did,account_id,extension_id,target_trunk_id)
VALUES (1,'01055550001',1,NULL,2), (1,'01055550002',1,1,NULL);
INSERT INTO outbound_routes (account_id,prefix,target_trunk_id) VALUES (1,'010',1),(1,'0',1);
INSERT INTO opensips.subscriber (username,domain) VALUES ('1001','example.test');
INSERT INTO opensips.address (grp,ip,port,proto) VALUES (1,'127.0.0.1',5062,'udp');
SQL
expect_error 1062 "${app[@]}" -e "INSERT INTO openvos.outbound_routes (account_id,prefix,target_trunk_id) VALUES (1,'010',1)"
expect_error 1452 "${app[@]}" -e "UPDATE openvos.inbound_routes SET account_id=2 WHERE extension_id=1"
expect_error 4025 "${app[@]}" -e "UPDATE openvos.inbound_routes SET target_trunk_id=2 WHERE extension_id=1"
expect_error 1142 "${app[@]}" -e "UPDATE opensips.location SET q=0"
expect_error 1143 "${app[@]}" -e "SELECT ha1 FROM opensips.subscriber"
expect_error 1142 "${sip[@]}" -e "SELECT * FROM openvos.accounts"
expect_error 1142 "${sip[@]}" -e "UPDATE opensips.subscriber SET domain='other.test'"
expect_error 1142 "${app[@]}" -e "CREATE TABLE opensips.extra(id INT)"
"${sip[@]}" -e "INSERT INTO opensips.acc (callid,time) VALUES ('test',NOW())"
[[ $("${app[@]}" -e "SELECT COUNT(*) FROM opensips.acc WHERE callid='test'") == 1 ]]
bash /database/init.sh ensure
[[ $("${app[@]}" -e "SELECT COUNT(*) FROM openvos.accounts") == 2 ]]

# 只在容器内生成最小配置，用同一回环 IP 的不同来源端口验证 permissions 实际查库。
umask 077
cat >/tmp/access.cfg <<CFG
socket=udp:127.0.0.1:5060
udp_workers=1
mpath="/usr/lib/x86_64-linux-gnu/opensips/modules/"
loadmodule "proto_udp.so"
loadmodule "sl.so"
loadmodule "db_mysql.so"
loadmodule "permissions.so"
modparam("permissions", "db_url", "mysql://opensips:$(sed -n 's/^password=//p' "$secrets/opensips.cnf")@127.0.0.1/opensips")
route {
    if (check_source_address(1)) sl_send_reply(200, "OK");
    else sl_send_reply(403, "Forbidden");
}
CFG
chown opensips /tmp/access.cfg
runuser -u opensips -- opensips -C -f /tmp/access.cfg
cd /devtools
python3 -B - <<'PY'
from smoke import options, service, udp, wait_ready

with service("opensips", "-F", "-u", "opensips", "-f", "/tmp/access.cfg"):
    with udp(5062) as allowed, udp(5064) as denied:
        allowed.settimeout(0.25)
        wait_ready(lambda: options(allowed, "200"))
        options(denied, "403")
PY
# 已初始化的库缺少原生版本记录时，重跑必须拒绝，并保留业务数据。
mariadb -e "UPDATE opensips.version SET table_name='invalid' WHERE table_name='uri'"
if bash /database/init.sh ensure >/tmp/partial.log 2>&1; then exit 1; fi
grep -q '原生表或版本记录不完整' /tmp/partial.log
[[ $("${app[@]}" -e "SELECT COUNT(*) FROM openvos.accounts") == 2 ]]
echo "OpenVOS MariaDB OK"
TEST
