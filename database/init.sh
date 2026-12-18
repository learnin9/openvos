#!/bin/bash
# Debian 13 同机部署，默认只读检查。ensure 供安装入口安全重跑。
set -euo pipefail
cd "$(dirname "$0")"

fail() { echo "$*" >&2; exit 1; }
mode=${1:-check}
[[ $# -le 1 && ( $mode == check || $mode == init || $mode == ensure ) ]] ||
    fail "用法：bash database/init.sh [check|init|ensure]"
[[ $EUID == 0 ]] || fail "请用 root 经本机 Unix socket 执行。"
db=(mariadb --no-defaults --protocol=socket --socket=/run/mysqld/mysqld.sock
    --user=root --batch --skip-column-names --default-character-set=utf8mb4)
query() { "${db[@]}" --execute="$1"; }

command -v openssl >/dev/null || fail "缺少 openssl"
version=$(opensips -V 2>&1)
echo "${version%%$'\n'*}"
[[ $version == "version: opensips 4.0."* ]] || fail "需要 OpenSIPS 4.0.x"
package_version() { dpkg-query -W -f='${db:Status-Status} ${Version}' "$1"; }
release=$(package_version opensips)
[[ $release == "installed 4.0."* ]] || fail "需要已安装的 OpenSIPS 4.0.x 软件包"
for package in opensips-mysql-module opensips-mysql-dbschema; do
    [[ $(package_version "$package") == "$release" ]] || fail "$package 与 opensips 版本不一致"
done

native=/usr/share/opensips/mysql
modules=(standard auth_db usrloc permissions drouting dialog acc)
for module in "${modules[@]}"; do
    [[ -s "$native/$module-create.sql" ]] || fail "缺少官方脚本 $module-create.sql"
done
[[ -s openvos/001_access.sql && -s opensips/grants.sql ]] || fail "项目 SQL 不完整"
server=$(query "SELECT VERSION()")
echo "MariaDB $server"
[[ $server == 11.8.*MariaDB* ]] || fail "当前部署脚本面向 Debian 13 的 MariaDB 11.8"
[[ $(query "SELECT @@bind_address, @@port, @@skip_networking, @@read_only") == $'127.0.0.1\t3306\t0\t0' ]] ||
    fail "本方案使用可写实例，监听 127.0.0.1:3306，请先核对 MariaDB 网络设置。"
conflicts=$(query "SELECT CONCAT('数据库 ', SCHEMA_NAME) FROM information_schema.SCHEMATA
    WHERE SCHEMA_NAME IN ('opensips','openvos')
    UNION ALL SELECT CONCAT('账号 ',User,'@',Host) FROM mysql.user
    WHERE User IN ('opensips','openvos')")
tables=(accounts extensions trunks inbound_routes outbound_routes)
verify() {
    local table
    local sip=(mariadb --defaults-file="$secrets/opensips.cnf" -BN)
    local app=(mariadb --defaults-file="$secrets/openvos.cnf" -BN)
    [[ $("${sip[@]}" -e 'SELECT CURRENT_USER()') == opensips@127.0.0.1 &&
       $("${app[@]}" -e 'SELECT CURRENT_USER()') == openvos@127.0.0.1 ]] ||
        fail "应用账号无法登录，请核对本机凭据。"
    local count
    count=$(query "SELECT COUNT(*) FROM opensips.version v
        JOIN information_schema.tables t ON t.table_schema='opensips' AND t.table_name=v.table_name
        WHERE v.table_name IN ('subscriber','uri','location','address','dr_gateways','dr_rules',
        'dr_carriers','dr_groups','dr_partitions','acc','missed_calls','dialog')")
    [[ $count == 12 ]] || fail "OpenSIPS 原生表或版本记录不完整。"
    "${sip[@]}" -e 'SELECT table_name,table_version FROM opensips.version ORDER BY table_name'
    for table in "${tables[@]}"; do
        "${app[@]}" -e "SELECT 1 FROM openvos.$table LIMIT 0"
    done
    echo "业务表检查通过：${tables[*]}"
}

if [[ -n $conflicts ]]; then
    if [[ $mode == ensure ]]; then
        markers=(/root/openvos-db.*/001_access.ok)
        if [[ ${#markers[@]} == 1 && -f ${markers[0]} ]]; then
            secrets=${markers[0]%/*}
            verify
            echo "已核验双库，跳过导入，保留账号和凭据 $secrets"
            exit 0
        fi
    fi
    fail "发现已有数据库或账号，停止初始化，未做修改。"$'\n'"$conflicts"
fi
echo "新装检查通过，OpenSIPS 软件包 $release"
[[ $mode != check ]] || exit 0

umask 077
secrets=$(mktemp -d /root/openvos-db.XXXXXXXX)
echo "客户端凭据目录 $secrets"
trap 'echo "初始化未完成。DDL 已生效的部分不会自动回滚，请保留凭据并核查现场。" >&2' ERR

query "CREATE DATABASE opensips CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;
       CREATE DATABASE openvos CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;"
for module in "${modules[@]}"; do
    "${db[@]}" opensips < "$native/$module-create.sql"
done
"${db[@]}" openvos < openvos/001_access.sql

for user in opensips openvos; do
    password=$(openssl rand -hex 24)
    printf '[client]\nhost=127.0.0.1\nport=3306\nprotocol=tcp\nuser=%s\npassword=%s\n' \
        "$user" "$password" > "$secrets/$user.cnf"
    # 客户端在 SQL 出错时可能回显原文，避免把口令写到部署日志。
    if ! "${db[@]}" 2>/dev/null <<SQL
CREATE USER '$user'@'127.0.0.1' IDENTIFIED BY '$password';
SQL
    then
        fail "创建 $user 账号失败，请检查密码策略、权限和已有账号。保留现场，勿直接重跑。"
    fi
done
unset password
"${db[@]}" < opensips/grants.sql
for table in "${tables[@]}"; do
    query "GRANT SELECT, INSERT, UPDATE, DELETE ON openvos.$table TO 'openvos'@'127.0.0.1'"
done

verify
printf '%s\n' "$release" > "$secrets/001_access.ok"
echo "双库初始化完成，尚未修改 OpenSIPS 配置。"
