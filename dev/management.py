"""一次性容器内验证 Go、MariaDB 和 OpenSIPS 4.x 的注册链路。"""
import sys
import hashlib
import http.client
import json
import os
import pty
import re
import select
import socket
import subprocess
import termios
import time
from uuid import uuid4

from smoke import receive, request, send, service, wait_ready

PASSWORD = "local-phone-pass"
NEW_PASSWORD = "new-local-phone-pass"
DIGEST_ALGORITHMS = {"SHA-512-256": "sha512_256", "SHA-256": "sha256", "MD5": "md5"}
cookie = ""


def api(path, body=None, status=200, method=None, login=True):
    conn = http.client.HTTPConnection("127.0.0.1", 8080, timeout=4)
    headers = {"Content-Type": "application/json", "X-OpenVOS": "1"}
    if login:
        headers["Cookie"] = cookie
    conn.request(method or ("POST" if body else "GET"), "/api/" + path,
                 json.dumps(body) if body else None, headers)
    response = conn.getresponse()
    raw = response.read()
    conn.close()
    assert response.status == status, (path, response.status, raw[:250])
    assert PASSWORD.encode() not in raw and NEW_PASSWORD.encode() not in raw and b"ha1" not in raw
    return json.loads(raw) if raw else None


def check_page(host="127.0.0.1"):
    page = http.client.HTTPConnection(host, 8080, timeout=4)
    page.request("GET", "/")
    index = page.getresponse()
    assert index.status == 200
    asset = re.search(r'src="(/_next/static/[^"]+\.js)"', index.read().decode())[1]
    page.request("GET", asset)
    script = page.getresponse()
    assert script.status == 200 and script.read()
    page.close()


def provision():
    api("access", status=401, login=False)
    account = dict(code="A01", name="测试账户", billingMode="prepaid", enabled=True)
    api("accounts", account, 201)
    api("accounts", account, 409)
    aid = api("access")["accounts"][0]["id"]
    phone = dict(accountId=aid, username="1001", domain="SIP.TEST", password=PASSWORD, enabled=True)
    api("extensions", phone, 201)
    api("extensions", phone, 409)
    api("extensions", dict(phone, username="1002"), 409)
    assert len(api("access")["extensions"]) == 1
    extension = api("access")["extensions"][0]
    assert extension["domain"] == "sip.test" and not extension["online"]
    edit = f"extensions/{extension['id']}"
    del phone["password"]
    api(edit, phone, 204, "PUT")
    api(edit, dict(phone, domain="new.sip.test"), 400, "PUT")
    api(edit, dict(phone, username="1002", password=NEW_PASSWORD), 409, "PUT")
    assert api("access")["extensions"][0] == extension
    trunk = dict(code="GW1", kind="carrier", sourceIp="192.0.2.1", sourcePort=5060, sourceProto="udp",
                 gatewayIp="192.0.2.1", gatewayPort=5060, gatewayProto="udp", allowSend=True, allowReceive=True)
    api("trunks", trunk, 201)
    api("trunks", dict(trunk, code="GW2", sourcePort=5061), 201)
    second, first = api("access")["trunks"]
    assert first["sourceIp"] == "192.0.2.1"
    api("inbound", dict(accountId=aid, sourceTrunkId=first["id"], did="010123",
                        extensionId=extension["id"], enabled=True), 201)
    for prefix, priority, target in [("0", 9, first), ("010", 1, first), ("010", 2, second)]:
        api("outbound", dict(accountId=aid, prefix=prefix, priority=priority,
                             targetTrunkId=target["id"], enabled=True), 201)
    number = dict(accountId=aid, number="010123")
    assert api("preview", number)["code"] == "GW2"
    api("trunks/" + second["id"], {"allowSend": False}, 204, "PATCH")
    assert api("preview", number) == dict(code="GW1", prefix="010", priority=1)
    assert api("access")["inbound"][0]["did"] == "010123"
    return aid, extension["id"]


def register(sock, seq, status, expires=180, domain="sip.test", password=PASSWORD, algorithm=None):
    def digest(value):
        return hashlib.new(DIGEST_ALGORITHMS[algorithm], value.encode()).hexdigest()

    uri = "sip:127.0.0.1"
    address, port = sock.getsockname()
    aor = f"sip:1001@{domain}"
    auth = ""
    for step in range(2):
        headers = [
            "REGISTER " + uri + " SIP/2.0",
            f"Via: SIP/2.0/UDP {address}:{port};branch=z9hG4bK" + uuid4().hex,
            f"From: <{aor}>;tag=phone", f"To: <{aor}>",
            f"Call-ID: lab-phone-{port}", f"CSeq: {seq + step} REGISTER", "Max-Forwards: 10",
        ]
        if expires is not None:
            headers.append(f"Contact: <sip:1001@{address}:{port}>;expires={expires}")
        if auth:
            send(sock, headers + [auth])
            reply = receive(sock, "SIP/2.0 " + str(status))
            return reply, tuple(offered)
        send(sock, headers)
        challenge = receive(sock, "SIP/2.0 401")
        offered = {re.search(r'\balgorithm=([^,\s]+)', line)[1]: line
                   for line in challenge.splitlines() if line.lower().startswith("www-authenticate:")}
        assert offered and list(offered) == [name for name in DIGEST_ALGORITHMS if name in offered], challenge
        algorithm = algorithm or next(iter(offered))
        selected = offered[algorithm]
        assert f'realm="{domain}"' in selected
        nonce = re.search(r'nonce="([^"]+)"', selected)[1]
        cnonce = uuid4().hex
        ha1 = digest(f"1001:{domain}:{password}")
        response = digest(f'{ha1}:{nonce}:00000001:{cnonce}:auth:{digest("REGISTER:" + uri)}')
        auth = (f'Authorization: Digest username="1001", realm="{domain}", algorithm={algorithm}, '
                f'nonce="{nonce}", uri="{uri}", qop=auth, nc=00000001, cnonce="{cnonce}", response="{response}"')


def reset_admin(password, confirmation, success):
    master, slave = pty.openpty()
    try:
        proc = subprocess.Popen(["openvos", "--config", "/tmp/openvos.toml", "--reset_passwd"],
                                stdin=slave, stdout=slave, stderr=slave)
        try:
            output = bytearray()

            def expect(message):
                marker = message.encode()
                while marker not in output:
                    assert select.select([master], [], [], 5)[0], f"未收到提示 {message}"
                    output.extend(os.read(master, 4096))
                    assert password not in output and confirmation not in output, "终端回显了密码"

            def enter(message, value):
                expect(message)
                deadline = time.monotonic() + 3
                while termios.tcgetattr(slave)[3] & termios.ECHO:
                    assert time.monotonic() < deadline, "终端仍在回显密码"
                    time.sleep(0.01)
                os.write(master, value + b"\n")

            enter("请输入 admin 新密码", password)
            enter("请再次输入新密码", confirmation)
            expect("admin 密码已重置" if success else "两次输入的密码不一致")
            assert proc.wait(timeout=5) == (0 if success else 1)
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait(timeout=5)
    finally:
        os.close(master)
        os.close(slave)


if __name__ == "__main__" and len(sys.argv) > 1 and sys.argv[1].startswith("--reset-"):
    password = sys.stdin.buffer.readline().rstrip(b"\n")
    success = sys.argv[1] == "--reset-admin"
    reset_admin(password, password if success else b"mismatched-test-confirmation", success)
    sys.exit(0)


if __name__ == "__main__" and len(sys.argv) > 1:
    with service("openvos", "-config", "/tmp/openvos.toml"):
        wait_ready(lambda: api("access", status=401))
        check_page()
        if sys.argv[1] == "--restart":
            assert 0 < api("auth/captcha", status=429)["retryAfter"] <= 86400
        else:
            check_page("127.0.0.2")
            image = api("auth/captcha")
            assert set(image) == {"id", "image"} and image["image"].startswith("data:image/")
    sys.exit(0)

if __name__ == "__main__":
    cookie = sys.stdin.readline().strip()
    account_id, extension_id = provision()
    with (service("opensips", "-F", "-u", "opensips", "-f", "/tmp/openvos-sip/opensips.cfg"),
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as client,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as second_client):
        client.bind(("127.0.0.2", 5064))
        client.settimeout(0.4)
        second_client.bind(("127.0.0.2", 5065))
        second_client.settimeout(0.4)
        assert api("extensions/online") == []
        _, algorithms = wait_ready(lambda: register(client, 1, 200))
        seq = 3
        for algorithm in algorithms[1:]:
            register(client, seq, 200, algorithm=algorithm)
            seq += 2
        assert api("access")["extensions"][0]["online"]
        assert api("extensions/online") == [extension_id]

        first_contact = "<sip:1001@127.0.0.2:5064>"
        second_contact = "<sip:1001@127.0.0.2:5065>"
        register(second_client, 1, 401, password=NEW_PASSWORD)
        reply, _ = register(client, seq, 200, expires=None)
        assert first_contact in reply and second_contact not in reply, reply
        reply, _ = register(second_client, 3, 200)
        assert first_contact not in reply and second_contact in reply, reply
        seq += 2
        reply, _ = register(client, seq, 200, 0)
        assert first_contact not in reply and second_contact in reply, reply
        assert api("access")["extensions"][0]["online"]
        register(second_client, 5, 200, 0)
        assert not api("access")["extensions"][0]["online"]
        assert api("extensions/online") == []
        seq += 2

        if "SHA-256" in algorithms:
            # 在一次性数据库中模拟旧版仅保存 SHA-256 的话机。
            subprocess.run(["mariadb", "-e", "UPDATE opensips.subscriber SET ha1='', ha1_sha512t256='' "
                            "WHERE username='1001' AND domain='sip.test'"], check=True)
            register(client, seq, 200, algorithm="SHA-256")
            assert api("access")["extensions"][0]["online"]
            register(client, seq + 2, 200, 0, algorithm="SHA-256")
            seq += 4

        edit = f"extensions/{extension_id}"
        updated = dict(accountId=account_id, username="1001", domain="new.sip.test",
                       password=NEW_PASSWORD, enabled=True)
        api(edit, updated, 204, "PUT")
        api(edit, updated, 204, "PUT")
        for algorithm in algorithms:
            register(client, seq, 401, domain="new.sip.test", algorithm=algorithm)
            register(client, seq + 2, 200, domain="new.sip.test", password=NEW_PASSWORD, algorithm=algorithm)
            seq += 4
        phone = api("access")["extensions"][0]
        assert phone["id"] == extension_id and phone["domain"] == "new.sip.test" and phone["online"]
        request(client, "OPTIONS", seq, uri="sip:127.0.0.1")
        receive(client, "SIP/2.0 405")
        api("accounts/" + account_id, {"enabled": False}, 204, "PATCH")
        api("preview", dict(accountId=account_id, number="010123"), 404)
        register(client, seq + 1, 403, domain="new.sip.test", password=NEW_PASSWORD)
        api("accounts/" + account_id, {"enabled": True}, 204, "PATCH")
        api("extensions/" + extension_id, {"enabled": False}, 204, "PATCH")
        register(client, seq + 3, 403, domain="new.sip.test", password=NEW_PASSWORD)
print("OpenVOS 管理端与 Digest 注册验证通过")
