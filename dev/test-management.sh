#!/bin/bash
# 仅使用无外网、无端口映射的一次性 MariaDB 和 OpenSIPS 实例。
set -euo pipefail
cd "$(dirname "$0")/.."
binary=$(realpath "${1:-.local/openvos}")
runner=$(realpath "${2:-.local/management.test}")
test -f "$binary"
test -f "$runner"
docker run --rm -i --network none --tmpfs /var/lib/mysql \
    -v "$PWD/database:/database:ro" -v "$PWD/dev:/devtools:ro" \
    -v "$PWD/opensips:/templates:ro" -v "$PWD/rtpengine:/media-config:ro" -v "$binary:/usr/local/bin/openvos:ro" \
    -v "$runner:/usr/local/bin/management.test:ro" \
    openvos-db:trixie bash -seu <<'TEST'
set -o pipefail
umask 077
install -d -o nobody /run/mysqld
install -d -o opensips -g opensips /run/opensips
mariadb-install-db --no-defaults --datadir=/var/lib/mysql --user=nobody --skip-test-db >/tmp/init.log 2>&1
mariadbd --no-defaults --datadir=/var/lib/mysql --user=nobody --bind-address=127.0.0.1 \
    --socket=/run/mysqld/mysqld.sock --pid-file=/run/mysqld/server.pid 2>/tmp/db.log &
for _ in {1..100}; do
    if mariadb-admin ping --silent 2>/dev/null; then break; fi
    sleep 0.1
done
python3 -B /devtools/db-password.py
bash /database/init.sh ensure
secrets=(/root/openvos-db.*)
# 模拟旧版缺少封禁截止字段，启动时须保留已有失败计数并补列。
mariadb openvos <<'SQL'
CREATE TABLE admin_login_ips (
    ip VARCHAR(45) PRIMARY KEY,
    failures TINYINT UNSIGNED NOT NULL DEFAULT 0
) ENGINE=InnoDB;
INSERT INTO admin_login_ips VALUES ('192.0.2.10', 2);
-- 旧版中继只有固定地址。升级后应保留编码、双向权限、地址和唯一约束。
INSERT INTO trunks (code,kind,source_ip,source_port,source_proto,gateway_ip,gateway_port,gateway_proto,allow_receive,allow_send)
VALUES ('GW1','carrier','127.0.0.3',5070,'udp','127.0.0.4',5080,'udp',1,1);
-- 旧管理日志没有结束时间，升级后应保留原有记录。
CREATE TABLE operation_logs (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    created_at DATETIME(3) NOT NULL,
    operator VARCHAR(64) NOT NULL, ip VARCHAR(45) NOT NULL,
    resource VARCHAR(32) NOT NULL, action VARCHAR(16) NOT NULL,
    target_id BIGINT UNSIGNED NOT NULL, detail VARCHAR(240) NOT NULL,
    status BIGINT NOT NULL
) ENGINE=InnoDB;
INSERT INTO operation_logs VALUES (1, NOW(), 'admin', '', 'system', 'update', 0, '旧版日志', 200);
SQL
# 模拟已有原生订户，验证冲突时新话机也会回滚。
mariadb -e "INSERT INTO opensips.subscriber (username, domain) VALUES ('1002', 'sip.test')"
mkdir -p /tmp/openvos-sip/routes
cp /templates/opensips.cfg /tmp/openvos-sip/
# UDP 使用公告地址以验证通话 Record-Route，TCP 保留通配监听以验证 OPTIONS 出口地址。
sed -E 's/^(socket=udp:[^ ]+).*$/\1 as 127.0.0.1:5060/;
        s/^udp_workers=.*/udp_workers=4/;
        s/^syslog_enabled=.*/syslog_enabled=no/;
        s/^stderror_enabled=.*/stderror_enabled=yes/' \
    /templates/node.cfg >/tmp/openvos-sip/node.cfg
cp /templates/modules.cfg /tmp/openvos-sip/
cp /templates/routes/{main,registration,inbound,outbound}.cfg /tmp/openvos-sip/routes/
sed 's/timer_route\[carrier_options, 30\]/timer_route[carrier_options, 3]/' \
    /templates/routes/trunk-options.cfg >/tmp/openvos-sip/routes/trunk-options.cfg
if opensips -C -f /tmp/openvos-sip/opensips.cfg >/tmp/missing-database-config.log 2>&1; then
    echo "缺少数据库参数文件时配置检查应失败" >&2
    exit 1
fi
grep -q 'database.local.cfg' /tmp/missing-database-config.log
printf 'db_default_url = "mysql://opensips:%s@127.0.0.1/opensips"\n' \
    "$(sed -n 's/^password=//p' "$secrets/opensips.cnf")" >/tmp/openvos-sip/database.local.cfg
printf '\nmodparam("tm", "fr_timeout", 2)\n' >>/tmp/openvos-sip/modules.cfg
# 仅隔离测试将最短注册时间降到 1 秒，验证位置自然过期。
printf 'modparam("registrar", "min_expires", 1)\n' >>/tmp/openvos-sip/modules.cfg
chown -R opensips:opensips /tmp/openvos-sip
opensips -V
runuser -u opensips -- opensips -C -f /tmp/openvos-sip/opensips.cfg
cat >/tmp/openvos.toml <<TOML
[admin]
port=8080
[database]
address="127.0.0.1:3306"
user="openvos"
password="$(sed -n 's/^password=//p' "$secrets/openvos.cnf")"
[log]
file="/tmp/manager.json"
level="info"
max_size_mb=1
max_backups=2
max_age_days=1
TOML
management.test -test.run '^TestReportBootstrap$' -test.v -integration
python3 -B /devtools/management.py --startup
[[ $(mariadb -BN openvos -e "SELECT failures+blocked_until FROM admin_login_ips WHERE ip='192.0.2.10'") == 2 ]]
management.test -test.run '^TestManagement$' -test.v -integration
management.test -test.run '^TestPDFReportVolumes$' -test.v
grep -Fq 'SIP INVITE direction=outbound code=407 call_id=outbound-phone' /tmp/opensips.log
grep -Fq 'SIP INVITE 转发 direction=outbound call_id=outbound-phone' /tmp/opensips.log
grep -Fq 'SIP INVITE 应答 code=200 call_id=outbound-phone' /tmp/opensips.log
grep -Fq 'SIP BYE 转发 call_id=outbound-phone' /tmp/opensips.log
python3 -B /devtools/management.py --restart
trap 'echo "重启后数据校验未通过，见 $BASH_COMMAND" >&2' ERR
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM operation_logs WHERE id=1 AND detail='旧版日志' AND finished_at IS NULL") == 1 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM report_progress WHERE id=1") == 1 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM admin_users WHERE username='admin' AND must_change=0 AND LENGTH(password_hash)=60") == 1 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM accounts") == 2 ]]
[[ $(mariadb -BN openvos -e "SELECT CONCAT(balance, '/', credit_limit) FROM accounts WHERE code='A01'") == "-1483999/2000000" ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM number_mappings WHERE enabled=1 AND caller='88001' AND username='1001'") == 1 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM trunks WHERE code='PBX2' AND JSON_VALUE(plan,'$.billExtension')=1") == 1 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM recharges WHERE account_id<>0") == 6 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM recharges WHERE carrier_account_id<>0") == 1 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM carrier_debits") == 4 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM carrier_accounts WHERE number='00789' AND balance=-49999 AND credit_limit=49999 AND billing_mode='prepaid' AND enabled=1 AND check_balance=1 AND alert_threshold=1") == 1 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM debt_notices WHERE carrier_balance=-49999 AND carrier_threshold=1") == 1 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM call_debits") == 5 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM call_records r JOIN call_debits d ON r.id=d.call_record_id WHERE r.call_id='dynamic-out' AND r.charge_sale=12000 AND d.amount=12000 AND r.charge_cost=50000") == 1 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM debt_notices WHERE account_code='A01' AND balance=-2459999") == 1 ]]
[[ $(mariadb -BN openvos -e "SELECT LENGTH(smtp_password)>0 AND smtp_password<>'local-only-secret' AND LENGTH(wecom_key)>0 AND wecom_key<>'local-test-only-0001' FROM settings WHERE id=1") == 1 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM accounts a JOIN rate_groups g ON a.rate_group_id=g.id WHERE g.kind='sale'") == 1 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM rates WHERE first_price=12000") == 1 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM trunks WHERE code IN ('GW1-EDIT', 'PBX1') AND max_calls=1") == 2 ]]
[[ $(mariadb -BN openvos -e "SELECT max_calls FROM extensions WHERE username='1001'") == 3 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM call_records WHERE direction='inbound' AND rejected=0 AND ended_at IS NOT NULL AND call_id NOT LIKE 'dynamic-%'") == 16 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM call_records WHERE rejected=1 AND (ended_by<>'failed' OR ended_at IS NULL OR rated_at IS NOT NULL OR relayed_at IS NOT NULL OR failure_reason='')") == 0 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM call_records WHERE call_id='dynamic-offline' AND rejected=1 AND failure_reason='trunk_offline'") == 1 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM call_records WHERE call_id='dynamic-in' AND ended_at IS NOT NULL AND sip_code=200 AND caller='88001' AND sent_called='021123'") == 1 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM trunks WHERE access_mode='dynamic' AND source_ip IS NULL AND gateway_ip IS NULL") == 2 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM call_records WHERE call_id LIKE 'limit-%' AND sip_code=480 AND failure_reason='over_limit' AND ended_by='failed' AND answered_at IS NULL") == 8 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM call_records WHERE direction='outbound' AND answered_at IS NOT NULL AND ended_at IS NOT NULL") == 5 ]]
[[ $(mariadb -BN openvos -e "SELECT COUNT(*) FROM call_records WHERE call_id='outbound-phone' AND charge_sale=3000000 AND charge_cost=50000 AND charge_profit=2950000") == 1 ]]
trap - ERR
management.test -test.run '^TestCarrierSettlement$' -test.v -integration
management.test -test.run '^TestCallStatistics$' -test.v -integration
management.test -test.run '^TestRemovalIntegrity$' -test.v -integration
management.test -test.run '^TestMonthlyMinimum$' -test.v -integration
echo "业务库启动迁移、首登改密、封禁重启保留、运营商结算与管理联调通过"
TEST
