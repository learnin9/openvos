"""在一次性数据库中模拟终端输入，确认改密前后的行为。"""
import os
import pty
import secrets
import select
import subprocess
import termios


def unchanged():
    # 只查询是否仍处于未设置密码的初始状态。
    result = subprocess.check_output([
        "mariadb", "--no-defaults", "-BN", "-e",
        "SELECT authentication_string='invalid' FROM mysql.user "
        "WHERE User='root' AND Host='localhost'; "
        "SELECT COUNT(*) FROM information_schema.schemata "
        "WHERE schema_name IN ('opensips','openvos')",
    ])
    assert result == b"1\n0\n"


token = secrets.token_hex(16)
password = ("试用 " + token + "'\";!# $\\n\\t\\").encode()
master, slave = pty.openpty()
proc = subprocess.Popen(["bash", "/database/init.sh", "ensure"], stdin=slave,
                        stdout=slave, stderr=slave)
output = bytearray()


def expect(prompt):
    marker = prompt.encode()
    while marker not in output:
        assert proc.poll() is None, f"初始化在 {prompt} 前退出"
        assert select.select([master], [], [], 15)[0], f"未收到提示 {prompt}"
        output.extend(os.read(master, 4096))
        assert token.encode() not in output, "密码出现在终端输出中"
    del output[:output.index(marker) + len(marker)]


def enter(prompt, value):
    expect(prompt)
    assert not termios.tcgetattr(slave)[3] & termios.ECHO, "终端仍在回显密码"
    os.write(master, value + b"\n")


first = "请输入 MariaDB 的 root 新密码："
second = "请再次输入 MariaDB 的 root 新密码："
expect("请修改 MariaDB 的 root 密码")
enter(first, b"")
expect("密码不能为空")
enter(first, password)
enter(second, b"different")
expect("两次输入的密码不一致")
unchanged()
enter(first, password)
enter(second, password)
expect("新密码登录验证通过")
expect("双库初始化完成")
assert proc.wait(timeout=10) == 0
os.close(master)
os.close(slave)

# 等客户端进入密码提示再发送，避免终端切换输入模式时清空预输入的字符。
with subprocess.Popen([
    "script", "-qeE", "never", "-c",
    "mariadb --no-defaults --protocol=tcp -h127.0.0.1 -uroot -p -BN "
    "-e 'SELECT CURRENT_USER(), COUNT(*) FROM opensips.version'",
    "/dev/null",
], stdin=subprocess.PIPE, stdout=subprocess.PIPE) as client:
    assert select.select([client.stdout], [], [], 10)[0]
    assert client.stdout.read(len(b"Enter password: ")) == b"Enter password: "
    result, _ = client.communicate(password + b"\n", timeout=10)
    assert client.returncode == 0
assert b"root@localhost\t12" in result
print("MariaDB 中文交互、密码确认、新密码登录及 SQL 导入通过")
