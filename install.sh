#!/bin/bash
# OpenVOS 系统基础服务安装。使用 bash install.sh --install 显式执行。
set +x
set -euo pipefail
cd "$(dirname "$0")"
export LC_ALL=C

fail() { echo "$*" >&2; exit 1; }
kernel_notice() {
    echo "新装 RTPengine 内核转发前，请先执行 apt update && apt upgrade，确认内核升级完成后执行 reboot。"
    echo "重新登录后用 uname -r 确认已运行新内核，再安装服务，减少头文件不匹配导致的 DKMS 编译失败。"
}
usage() {
    echo "用法：bash install.sh [--check | --install [--userspace]]"
    kernel_notice
}
mode=${1:---check}
case "$mode" in
    -h|--help) usage; exit 0 ;;
    --check) (( $# <= 1 )) || { usage; exit 2; } ;;
    --install) [[ $# == 1 || ( $# == 2 && $2 == --userspace ) ]] || { usage; exit 2; } ;;
    *) usage; exit 2 ;;
esac
[[ $EUID == 0 ]] || fail "请以 root 执行。"
# shellcheck source=/dev/null
source /etc/os-release
[[ $ID == debian && $VERSION_ID == 13 && $(dpkg --print-architecture) == amd64 ]] ||
    fail "仅支持 Debian 13 amd64。"
[[ -d /run/systemd/system ]] || fail "需要运行 systemd 的 Debian 主机或完整虚拟机。"
sip_configs=(opensips/{opensips,node,modules,database.example}.cfg)
sip_routes=(opensips/routes/{main,registration,trunk-options,inbound,outbound}.cfg)
sip_pending=/etc/opensips/.openvos-install-pending
for file in database/{init.sh,opensips/grants.sql,openvos/001_access.sql} \
    "${sip_configs[@]}" "${sip_routes[@]}" \
    opensips/logging/{rsyslog,logrotate}.conf rtpengine/{rtpengine,rtpengine-kernel}.conf; do
    [[ -s $file ]] || fail "缺少 $file，请使用完整项目目录。"
done
installed() {
    local status
    status=$(dpkg-query -W -f='${db:Status-Status} ${Version}' "$1" 2>/dev/null) || return 0
    if [[ $status == installed* ]]; then echo "${status#installed }"; fi
}

sip=$(installed opensips)
rtp=$(installed rtpengine-daemon)
db=$(installed mariadb-server)
sngrep_version=$(installed sngrep)
[[ -z $sip || $sip == 4.0.* ]] || fail "发现不兼容的 OpenSIPS $sip，停止安装。"
[[ -z $rtp || $rtp == 12.5.* ]] || fail "发现不兼容的 RTPengine $rtp，停止安装。"
[[ -z $db || ${db#*:} == 11.8.* ]] || fail "发现不兼容的 MariaDB $db，停止安装。"
if [[ -z $db ]] && { command -v mysqld >/dev/null || [[ -e /var/lib/mysql/mysql ]]; }; then
    fail "发现未由 mariadb-server 管理的数据库，请先核对实例。"
fi
for pair in "opensips:$sip" "rtpengine:$rtp"; do
    name=${pair%:*}
    if [[ -z ${pair#*:} ]] && { command -v "$name" >/dev/null || [[ -e /etc/$name ]]; }; then
        if [[ $name == opensips && -f $sip_pending ]]; then continue; fi
        fail "检测到已有 $name 程序或配置目录，拒绝覆盖，请先核对安装来源。"
    fi
done
configure_sip=false
if [[ -z $sip || -f $sip_pending ]]; then configure_sip=true; fi
media=kernel
if [[ -n $rtp ]]; then media=existing
elif [[ ${2:-} == --userspace ]]; then media=userspace
fi
echo "Debian 13 amd64，内核 $(uname -r)"
echo "OpenSIPS ${sip:-待安装}，RTPengine ${rtp:-待安装}（$media），MariaDB ${db:-待安装}"
echo "sngrep ${sngrep_version:-待安装}（按需启动）"
if [[ $media == kernel ]]; then
    kernel_notice
fi
if [[ $mode == --check ]]; then
    for service in opensips rtpengine-daemon mariadb rsyslog.service logrotate.timer; do
        echo "$service $(systemctl is-active "$service" || true)"
    done
    echo "仅检查系统、已装版本与文件。安装请运行 bash install.sh --install"
    exit 0
fi

exec 9>/run/lock/openvos-install.lock
flock -n 9 || fail "另一个安装进程正在运行。"
export DEBIAN_FRONTEND=noninteractive
apt_install() {
    apt-get -y --no-remove --no-install-recommends --no-upgrade \
        -o Dpkg::Options::=--force-confold install "$@"
}
update_index() { apt-get -o APT::Update::Error-Mode=any -o Acquire::Retries=3 update; }

echo "1/4 检查软件源和依赖"
update_index
apt_install ca-certificates curl openssl rsyslog logrotate fonts-droid-fallback fonts-dejavu-core
key=/usr/share/keyrings/opensips-org.gpg
list=/etc/apt/sources.list.d/opensips.list
repo="deb [signed-by=$key] https://apt.opensips.org trixie 4.0-releases"
if ! apt-cache policy opensips | grep -F 'https://apt.opensips.org trixie/4.0-releases' >/dev/null; then
    [[ ! -e $list ]] || fail "已有 $list 但未找到 4.0 官方源，请检查 APT 配置。"
    if [[ ! -e $key ]]; then
        tmp=$(mktemp)
        trap 'rm -f -- "$tmp"' EXIT
        curl -fsSL --retry 3 https://apt.opensips.org/opensips-org.gpg -o "$tmp"
        echo "ff596e24d67187fce2d6634a727a97693000d6a1acb3dd1615e89b76b06ae26d  $tmp" | sha256sum -c -
        install -m 0644 "$tmp" "$key"
    fi
    printf '%s\n' "$repo" > "$list"
    update_index
fi

release=${sip:-$(apt-cache policy opensips | awk '/Candidate:/ {print $2}')}
[[ $release == 4.0.* ]] || fail "未找到 OpenSIPS 4.0.x，请检查候选版本。"
packages=(mariadb-server mariadb-client sngrep util-linux)
for pkg in opensips opensips-auth-modules opensips-mysql-module opensips-mysql-dbschema opensips-restclient-module; do
    current=$(installed "$pkg")
    [[ -z $current || $current == "$release" ]] || fail "$pkg 与 OpenSIPS $release 版本不一致。"
    packages+=("$pkg=$release")
done
case "$media" in
    kernel) packages+=("linux-headers-$(uname -r)" dkms kmod nftables rtpengine) ;;
    userspace) packages+=(rtpengine-daemon) ;;
esac
apt_install -s "${packages[@]}" >/dev/null ||
    fail "依赖检查失败，请核对软件源、OpenSIPS 版本和当前内核头文件。"

echo "2/4 安装缺失的软件包，已有服务保留原配置"
rsyslog_rule=/etc/rsyslog.d/30-openvos-opensips.conf
rotation_rule=/etc/logrotate.d/openvos-opensips
if [[ ! -e $rotation_rule && ! -L $rotation_rule ]]; then
    # 安装前检查是否有其他轮转规则管理同一个日志文件。
    if ! rotation_check=$(
        candidate=$(mktemp) || exit 1
        trap 'rm -f -- "$candidate"' EXIT
        install -m 0600 "opensips/logging/logrotate.conf" "$candidate" || exit 1
        logrotate --debug /etc/logrotate.conf "$candidate" 2>&1
    ); then
        fail "OpenSIPS 日志轮转配置检查失败：$rotation_check"
    fi
    install -D -m 0644 "opensips/logging/logrotate.conf" "$rotation_rule"
fi
if [[ ! -e $rsyslog_rule && ! -L $rsyslog_rule ]]; then
    install -D -m 0644 "opensips/logging/rsyslog.conf" "$rsyslog_rule"
fi
rsyslogd -N1 || fail "rsyslog 配置检查失败，请检查 $rsyslog_rule 及现有规则。"
if ! rotation_check=$(logrotate --debug /etc/logrotate.conf 2>&1); then
    fail "日志轮转配置检查失败：$rotation_check"
fi
systemctl enable rsyslog.service
systemctl restart rsyslog.service
systemctl enable --now logrotate.timer

# 包安装和中断后的系统重启都须等待业务配置准备好。
if $configure_sip; then
    install -d /etc/opensips /etc/systemd/system/opensips.service.d
    install -m 0600 /dev/null "$sip_pending"
    cat >/etc/systemd/system/opensips.service.d/10-openvos-database.conf <<'UNIT'
[Unit]
Wants=mariadb.service
After=mariadb.service
ConditionPathExists=!/etc/opensips/.openvos-install-pending
ConditionPathExists=/etc/opensips/database.local.cfg
UNIT
    systemctl daemon-reload
fi
if [[ -z $rtp ]]; then
    template=rtpengine/rtpengine-kernel.conf
    if [[ $media == userspace ]]; then template=rtpengine/rtpengine.conf; fi
    install -D -m 0644 "$template" /etc/rtpengine/rtpengine.conf
fi
apt_install "${packages[@]}"
opensips -V
rtpengine --version
/usr/bin/sngrep -V

echo "3/4 准备 MariaDB，首次初始化时设置 root 密码并导入双库 SQL"
systemctl enable --now mariadb
bash database/init.sh ensure

if $configure_sip; then
    install -d /etc/opensips/routes
    install -m 0644 "${sip_configs[@]}" /etc/opensips/
    install -m 0644 "${sip_routes[@]}" /etc/opensips/routes/
    if [[ ! -e /etc/opensips/database.local.cfg && ! -L /etc/opensips/database.local.cfg ]]; then
        markers=(/root/openvos-db.*/001_access.ok)
        [[ ${#markers[@]} == 1 && -f ${markers[0]} ]] || fail "未找到唯一的数据库初始化凭据目录。"
        password=$(sed -n 's/^password=//p' "${markers[0]%/*}/opensips.cnf")
        [[ $password =~ ^[[:xdigit:]]{48}$ ]] || fail "OpenSIPS 数据库凭据格式不正确，请核对 opensips.cnf。"
        candidate=$(mktemp /etc/opensips/.database.local.cfg.XXXXXXXX)
        printf 'db_default_url = "mysql://opensips:%s@127.0.0.1/opensips"\n' "$password" > "$candidate"
        unset password
        chown root:opensips "$candidate"
        chmod 0640 "$candidate"
        mv -T -- "$candidate" /etc/opensips/database.local.cfg
    fi
    runuser -u opensips -- opensips -C -f /etc/opensips/opensips.cfg
else
    opensips -C -f /etc/opensips/opensips.cfg
fi

echo "4/4 启动并检查基础服务"
if [[ $media == kernel ]]; then
    modprobe xt_RTPENGINE || fail "内核模块不可用，请检查 dkms status 和内核签名。"
    systemctl restart rtpengine-daemon
fi
if $configure_sip; then
    rm -- "$sip_pending"
fi
systemctl enable --now rtpengine-daemon opensips
for service in mariadb rtpengine-daemon opensips rsyslog.service logrotate.timer; do
    systemctl is-active --quiet "$service" || fail "$service 未正常启动，请查看 journalctl -u $service"
done
if [[ $media == kernel ]]; then
    [[ -r /proc/rtpengine/0/status ]] || fail "RTPengine 内核表 0 未建立。"
    rtpengine --config-file=/etc/rtpengine/rtpengine.conf --nftables-status
fi
echo "基础服务和数据库检查完成。"
if $configure_sip; then
    echo "已部署 OpenSIPS 业务配置。请启动 OpenVOS 管理端并配置账户、话机、中继和路由。"
fi
echo "OpenSIPS 日志：/var/log/opensips/opensips.log，轮转由 logrotate.timer 调度。"
if [[ $media == kernel ]]; then
    echo "验收后建议按 README.md 关闭内核自动升级，定期手动安装内核安全补丁并验证 RTPengine 内核转发。"
fi
