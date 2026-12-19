#!/bin/bash
# Debian 13 同机部署，默认只读检查。ensure 供安装入口安全重跑。
set +x
set -euo pipefail
cd "$(dirname "$0")"

fail() { echo "$*" >&2; exit 1; }
mode=${1:-check}
[[ $# -le 1 && ( $mode == check || $mode == init || $mode == ensure ) ]] ||
    fail "用法：bash database/init.sh [check|init|ensure]"
[[ $EUID == 0 ]] || fail "请用 root 经本机 Unix socket 执行。"
unset MYSQL_PWD root_password
socket=(--no-defaults --protocol=socket --socket=/run/mysqld/mysqld.sock)
admin=(--user=root --batch --skip-column-names --default-character-set=utf8mb4)

# 每次连接通过匿名管道提供临时客户端配置，不将 root 密码放入参数、环境变量或持久文件。
root_options() {
    local value=${root_password//\\/\\\\}
    value=${value//\"/\\\"}
    printf '[client]\npassword="%s"\n' "$value"
}
db() {
    if [[ -v root_password ]]; then
        mariadb --defaults-file=<(root_options) --protocol=tcp --host=127.0.0.1 --port=3306 \
            "${admin[@]}" "$@"
    else
        mariadb "${socket[@]}" "${admin[@]}" "$@"
    fi
}
query() { db --execute="$1"; }

set_root_password() {
    local first second
    [[ -t 0 ]] || fail "请在交互式终端中设置 MariaDB 的 root 密码，尚未修改数据库。"
    [[ $(query 'SELECT CURRENT_USER()') == root@localhost ]] ||
        fail "需要使用 MariaDB 的 root@localhost 账号初始化。"
    echo "请修改 MariaDB 的 root 密码。已有密码将被替换，输入时不回显。"
    while true; do
        IFS= read -r -s -p "请输入 MariaDB 的 root 新密码：" first || fail "已取消，未修改密码。"
        echo
        if [[ ! $first =~ [^[:space:]] ]]; then
            echo "密码不能为空或全为空格，请重新输入。"
            continue
        fi
        IFS= read -r -s -p "请再次输入 MariaDB 的 root 新密码：" second || fail "已取消，未修改密码。"
        echo
        [[ $first == "$second" ]] && break
        echo "两次输入的密码不一致，请重新输入。"
    done

    # 保留 Debian 的 unix_socket 维护通道。关闭反斜杠转义后，只需对单引号进行双写。
    if ! db --binary-mode 2>/dev/null <<SQL
SET SESSION sql_mode='NO_BACKSLASH_ESCAPES';
SET PASSWORD FOR 'root'@'localhost' = PASSWORD('${first//\'/\'\'}');
SQL
    then
        fail "MariaDB root 密码修改失败，请检查账号认证方式和密码策略。未导入 SQL。"
    fi
    root_password=$first
    # 使用 TCP 重新认证，防止系统 root 通过 unix_socket 免密认证掩盖密码错误。
    [[ $(query "SELECT CURRENT_USER()='root@localhost' AND @@external_user IS NULL" 2>/dev/null) == 1 ]] ||
        fail "已执行密码修改，但新密码登录验证失败。请检查本机 TCP 登录配置，未导入 SQL。"
    echo "MariaDB root 密码已修改，新密码登录验证通过，开始导入 SQL。"
}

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
grant_business() {
    # GORM 只维护业务库。原生库继续按 grants.sql 逐表授权。
    query "GRANT SELECT, INSERT, UPDATE, DELETE, CREATE, ALTER, INDEX ON openvos.* TO 'openvos'@'127.0.0.1'"
}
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
            grant_business
            echo "已核验双库，跳过导入，保留账号和凭据 $secrets"
            exit 0
        fi
    fi
    fail "发现已有数据库或账号，停止初始化，未做修改。"$'\n'"$conflicts"
fi
echo "新装检查通过，OpenSIPS 软件包 $release"
[[ $mode != check ]] || exit 0

umask 077
set_root_password
secrets=$(mktemp -d /root/openvos-db.XXXXXXXX)
echo "客户端凭据目录 $secrets"
trap 'echo "初始化未完成。root 新密码和已执行的 DDL 不会自动回滚，请保留凭据并核查现场。" >&2' ERR

query "CREATE DATABASE opensips CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;
       CREATE DATABASE openvos CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;"
for module in "${modules[@]}"; do
    db opensips < "$native/$module-create.sql"
done
db openvos < openvos/001_access.sql

for user in opensips openvos; do
    password=$(openssl rand -hex 24)
    printf '[client]\nhost=127.0.0.1\nport=3306\nprotocol=tcp\nuser=%s\npassword=%s\n' \
        "$user" "$password" > "$secrets/$user.cnf"
    # 客户端在 SQL 出错时可能回显原文，避免把口令写到部署日志。
    if ! db 2>/dev/null <<SQL
CREATE USER '$user'@'127.0.0.1' IDENTIFIED BY '$password';
SQL
    then
        fail "创建 $user 账号失败，请检查密码策略、权限和已有账号。保留现场，勿直接重跑。"
    fi
done
unset password
db < opensips/grants.sql
grant_business

verify
unset root_password
printf '%s\n' "$release" > "$secrets/001_access.ok"
echo "双库初始化完成，尚未修改 OpenSIPS 配置。"
