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
from contextlib import contextmanager
from uuid import uuid4

from smoke import media, ng, receive, relay_port, request, respond, sdp, send, service, udp, wait_ready

PASSWORD = "local-phone-pass"
NEW_PASSWORD = "new-local-phone-pass"
DIGEST_ALGORITHMS = {"SHA-512-256": "sha512_256", "SHA-256": "sha256", "MD5": "md5"}
cookie = ""


@contextmanager
def media_service():
    with service("rtpengine", "--config-file=/media-config/rtpengine.conf"):
        wait_ready(lambda: ng("list"))
        yield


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
    trunk = dict(code="GW1", kind="carrier", sourceIp="127.0.0.3", sourcePort=5070, sourceProto="udp",
                 gatewayIp="127.0.0.4", gatewayPort=5080, gatewayProto="udp", allowSend=True, allowReceive=True)
    api("trunks", trunk, 201)
    api("trunks", dict(trunk, code="GW2", sourcePort=5071, gatewayPort=5081), 201)
    second, first = api("access")["trunks"]
    assert first["sourceIp"] == "127.0.0.3" and first["gatewayIp"] == "127.0.0.4"
    assert (second["sourcePort"], second["gatewayPort"]) == (5071, 5081)
    second_edit = "trunks/" + second["id"]
    second_config = dict(trunk, code="GW2", sourcePort=5071, gatewayPort=5081)
    api(second_edit, dict(second_config, kind="customer", accountId=aid), 204, "PUT")
    assert api("access")["trunks"][0]["accountId"] == aid
    api(second_edit, second_config, 204, "PUT")
    assert api("access")["trunks"][0]["accountId"] is None
    api("trunks", dict(trunk, code="PBX1", kind="customer", accountId=aid,
                       sourceIp="127.0.0.6", gatewayIp="127.0.0.6", gatewayPort=5090), 201)
    customer = api("access")["trunks"][0]
    assert customer["accountId"] == aid
    api("inbound", dict(accountId=aid, sourceTrunkId=first["id"], did="010123",
                        extensionId=extension["id"], enabled=True), 201)
    api("inbound", dict(accountId=aid, sourceTrunkId=first["id"], did="010124",
                        targetTrunkId=customer["id"], enabled=True), 201)
    for prefix, priority, target in [("0", 9, first), ("010", 1, first), ("010", 2, second)]:
        api("outbound", dict(accountId=aid, prefix=prefix, priority=priority,
                             targetTrunkId=target["id"], enabled=True), 201)
    number = dict(accountId=aid, number="010123")
    assert api("preview", number)["code"] == "GW2"
    first_edit = "trunks/" + first["id"]
    api(first_edit, dict(trunk, kind="customer", accountId=aid), 409, "PUT")
    api(first_edit, dict(trunk, code="GW2"), 409, "PUT")
    api(first_edit, dict(trunk, sourcePort=5071), 409, "PUT")
    api(first_edit, trunk, 204, "PUT")
    api(first_edit, dict(trunk, code="GW1-EDIT", sourcePort=5075, gatewayPort=5082, allowReceive=False), 204, "PUT")
    api("trunks/9999", trunk, 404, "PUT")
    api("trunks/" + second["id"], {"allowSend": False}, 204, "PATCH")
    assert api("preview", number) == dict(code="GW1-EDIT", prefix="010", priority=1)
    updated = next(t for t in api("access")["trunks"] if t["id"] == first["id"])
    assert updated["sourcePort"] == 5075 and updated["gatewayPort"] == 5082
    assert not updated["allowReceive"] and updated["allowSend"]
    to_customer, to_phone = api("access")["inbound"]
    assert to_customer["did"] == "010124" and to_customer["targetTrunkId"] == customer["id"]
    assert to_phone["did"] == "010123" and to_phone["extensionId"] == extension["id"]
    assert to_customer["sourceTrunkId"] == to_phone["sourceTrunkId"] == first["id"]
    return aid, extension["id"]


def check_carrier_options(client):
    api("trunks", dict(code="GW-TCP", kind="carrier", sourceIp="127.0.0.3", sourcePort=5073, sourceProto="tcp",
                       gatewayIp="127.0.0.4", gatewayPort=5083, gatewayProto="tcp", allowSend=True), 201)
    api("trunks", dict(code="GW-TIMEOUT", kind="carrier", sourceIp="127.0.0.3", sourcePort=5074, sourceProto="udp",
                       gatewayIp="127.0.0.4", gatewayPort=5084, gatewayProto="udp", allowSend=True), 201)
    ids = {t["code"]: t["id"] for t in api("access")["trunks"]}
    assert all(sample == {} for sample in api("trunks/options").values())
    with (socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as carrier,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as other_ip,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as other_port,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as other_proto,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as gateway,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as disabled_gateway,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as silent_gateway,
          socket.socket(socket.AF_INET, socket.SOCK_STREAM) as tcp_carrier,
          socket.socket(socket.AF_INET, socket.SOCK_STREAM) as tcp_gateway):
        carrier.bind(("127.0.0.3", 5075))
        other_ip.bind(("127.0.0.5", 5075))
        other_port.bind(("127.0.0.3", 5070))
        other_proto.bind(("127.0.0.3", 5073))
        gateway.bind(("127.0.0.4", 5082))
        disabled_gateway.bind(("127.0.0.4", 5081))
        silent_gateway.bind(("127.0.0.4", 5084))
        tcp_gateway.bind(("127.0.0.4", 5083))
        tcp_gateway.listen(1)
        tcp_gateway.settimeout(5)
        carrier.settimeout(2)
        gateway.settimeout(5)
        uri = "sip:127.0.0.1"
        # 有意复用会生成不同 Via 地址的请求构造，授权以实际来源为准。
        request(carrier, "OPTIONS", 1, uri=uri)
        receive(carrier, "SIP/2.0 200")
        unmatched = [client, other_ip, other_port, other_proto]
        for sock in unmatched:
            request(sock, "OPTIONS", 2, uri=uri)
            request(sock, "INVITE", 3, uri=uri)
        assert not select.select(unmatched, [], [], 0.4)[0], "未授权来源收到 SIP 响应"
        request(carrier, "INFO", 4, uri=uri)
        receive(carrier, "SIP/2.0 405")
        request(carrier, "INVITE", 5, uri="sip:010123@127.0.0.1")
        receive(carrier, "SIP/2.0 404")

        tcp_carrier.bind(("127.0.0.3", 5073))
        tcp_carrier.settimeout(2)
        tcp_carrier.connect(("127.0.0.1", 5060))
        tcp_carrier.sendall(
            b"OPTIONS sip:127.0.0.1 SIP/2.0\r\n"
            b"Via: SIP/2.0/TCP 127.0.0.3:5073;branch=z9hG4bK-openvos-tcp;rport\r\n"
            b"From: <sip:carrier@127.0.0.3>;tag=lab\r\nTo: <sip:127.0.0.1>\r\n"
            b"Call-ID: carrier-options-tcp\r\nCSeq: 1 OPTIONS\r\nMax-Forwards: 70\r\nContent-Length: 0\r\n\r\n")
        receive(tcp_carrier, "SIP/2.0 200")

        probe, peer = gateway.recvfrom(16384)
        assert peer[1] == 5060, peer
        assert probe.startswith(b"OPTIONS sip:127.0.0.4:5082;transport=udp SIP/2.0"), probe
        respond(gateway, probe.decode())
        connection, _ = tcp_gateway.accept()
        with connection:
            connection.settimeout(3)
            with connection.makefile("rb") as request_stream:
                assert request_stream.readline().startswith(b"OPTIONS sip:127.0.0.4:5083;transport=tcp ")
                headers = []
                for line in iter(request_stream.readline, b"\r\n"):
                    assert line, "TCP OPTIONS 请求未结束"
                    if line.startswith(b"To:"):
                        line = line.rstrip() + b";tag=carrier\r\n"
                    if line.startswith((b"Via:", b"From:", b"To:", b"Call-ID:", b"CSeq:")):
                        headers.append(line)
                connection.sendall(b"SIP/2.0 200 OK\r\n" + b"".join(headers) + b"Content-Length: 0\r\n\r\n")
        assert not select.select([disabled_gateway], [], [], 0.2)[0], "收到已关闭送话中继的探测"

        def probe_result():
            status = api("trunks/options")
            if not status[ids["GW-TIMEOUT"]].get("outbound"):
                raise TimeoutError("未记录运营商的 OPTIONS 超时")
            assert status[ids["GW1-EDIT"]] == dict(inbound="ok", outbound="ok"), status
            assert status[ids["GW-TCP"]] == dict(inbound="ok", outbound="ok"), status
            assert status[ids["GW-TIMEOUT"]] == dict(outbound="failed"), status
            assert status[ids["GW2"]] == {} and ids["PBX1"] not in status, status
        wait_ready(probe_result)


def check_inbound_calls(phone, account_id, seq):
    trunks = {row["code"]: row for row in api("access")["trunks"]}
    carrier_id = trunks["GW1-EDIT"]["id"]
    api("trunks/" + carrier_id, dict(allowReceive=True), 204, "PATCH")
    with (socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as carrier,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as pbx, udp() as caller_rtp, udp() as callee_rtp):
        carrier.bind(("127.0.0.3", 5075))
        carrier.settimeout(3)
        pbx.bind(("127.0.0.6", 5090))
        pbx.settimeout(3)
        offer = sdp(caller_rtp.getsockname()[1])
        request(carrier, "INVITE", 1, uri="sip:99999@127.0.0.1", call="unknown-did")
        receive(carrier, "SIP/2.0 404")
        api("accounts/" + account_id, dict(enabled=False), 204, "PATCH")
        request(carrier, "INVITE", 1, uri="sip:010123@127.0.0.1", call="disabled-account", body=offer)
        receive(carrier, "SIP/2.0 404")
        api("accounts/" + account_id, dict(enabled=True), 204, "PATCH")
        for did, target, uri in [
            ("010123", phone, "sip:1001@127.0.0.2:5064"),
            ("010124", pbx, "sip:010124@127.0.0.6:5090;transport=udp"),
        ]:
            call = "inbound-" + did
            request(carrier, "INVITE", 1, uri=f"sip:{did}@127.0.0.1", call=call, body=offer)
            invite = receive(target, f"INVITE {uri} SIP/2.0")
            # 回应携带该端点的 Contact，供会话内 ACK 和 BYE 使用。
            contact = f"sip:{did}@{target.getsockname()[0]}:{target.getsockname()[1]}"
            reply_headers = ["SIP/2.0 200 OK"]
            for line in invite.splitlines():
                if line.startswith(("Via:", "Record-Route:", "From:", "To:", "Call-ID:", "CSeq:")):
                    reply_headers.append(line + (";tag=phone" if line.startswith("To:") else ""))
            reply_headers.append(f"Contact: <{contact}>")
            send(target, reply_headers, sdp(callee_rtp.getsockname()[1]))
            reply = receive(carrier, "SIP/2.0 200")
            record_route = re.search(r"Record-Route: (.+?)\r\n", reply)[1]
            request(carrier, "ACK", 1, contact, record_route, call=call)
            receive(target, f"ACK {contact} SIP/2.0")
            to_caller, to_callee = relay_port(invite), relay_port(reply)
            media(caller_rtp, callee_rtp, to_callee, to_caller, 1)
            media(callee_rtp, caller_rtp, to_caller, to_callee, 1)
            if target is phone:
                # 被叫依据收到的 Record-Route 决定 BYE 发往哪里。
                route = re.search(r"^Record-Route: (.+)\r$", invite, re.M)[1]
                route_host = re.fullmatch(r"<sip:127\.0\.0\.1(?::(\d+))?;.*>", route)
                assert route_host, route
                destination = ("127.0.0.1", int(route_host[1] or 5060))
                caller_contact = re.search(r"^Contact: <([^>]+)>", invite, re.M)[1]
                caller = re.search(r"^From: (.+)\r$", invite, re.M)[1]
                callee = next(line[4:] for line in reply_headers if line.startswith("To: "))
                address, port = phone.getsockname()
                send(phone, [
                    f"BYE {caller_contact} SIP/2.0",
                    f"Via: SIP/2.0/UDP {address}:{port};branch=z9hG4bK{uuid4().hex};rport",
                    f"From: {callee}", f"To: {caller}", f"Call-ID: {call}",
                    "CSeq: 1 BYE", "Max-Forwards: 70", f"Route: {route}",
                ], destination=destination)
                bye = receive(carrier, f"BYE {caller_contact} SIP/2.0")
                respond(carrier, bye)
                receive(phone, "SIP/2.0 200")
            else:
                request(carrier, "BYE", 2, contact, record_route, call=call)
                bye = receive(target, f"BYE {contact} SIP/2.0")
                respond(target, bye)
                receive(carrier, "SIP/2.0 200")
            assert not ng("list")["calls"], "挂断后 RTPengine 会话未释放"

        did_uri = "sip:010123@127.0.0.1"
        phone_uri = "sip:1001@127.0.0.2:5064"
        branch = uuid4().hex
        request(carrier, "INVITE", 1, did_uri, call="cancel-inbound", branch=branch, body=offer)
        invite = receive(phone, f"INVITE {phone_uri} SIP/2.0")
        respond(phone, invite, "180 Ringing")
        receive(carrier, "SIP/2.0 180")
        request(carrier, "CANCEL", 1, did_uri, call="cancel-inbound", branch=branch)
        cancel = receive(phone, f"CANCEL {phone_uri} SIP/2.0")
        respond(phone, cancel)
        receive(carrier, "SIP/2.0 200")
        respond(phone, invite, "487 Request Terminated")
        receive(phone, f"ACK {phone_uri} SIP/2.0")
        receive(carrier, "SIP/2.0 487")
        request(carrier, "ACK", 1, did_uri, call="cancel-inbound", branch=branch, tagged=True)
        assert not ng("list")["calls"], "取消后 RTPengine 会话未释放"

        register(phone, seq, 200, expires=0)
        request(carrier, "INVITE", 1, did_uri, call="offline-extension", body=offer)
        receive(carrier, "SIP/2.0 480")
        register(phone, seq + 2, 200)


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
    with (media_service(),
          service("opensips", "-F", "-u", "opensips", "-f", "/tmp/openvos-sip/opensips.cfg"),
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as client,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as second_client):
        client.bind(("127.0.0.2", 5064))
        client.settimeout(0.4)
        second_client.bind(("127.0.0.2", 5065))
        second_client.settimeout(0.4)
        assert api("extensions/online") == []
        _, algorithms = wait_ready(lambda: register(client, 1, 200))
        check_carrier_options(client)
        seq = 3
        for algorithm in algorithms[1:]:
            register(client, seq, 200, algorithm=algorithm)
            seq += 2
        check_inbound_calls(client, account_id, seq)
        seq += 4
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
        api("accounts/" + account_id, {"enabled": False}, 204, "PATCH")
        api("preview", dict(accountId=account_id, number="010123"), 404)
        register(client, seq + 1, 403, domain="new.sip.test", password=NEW_PASSWORD)
        api("accounts/" + account_id, {"enabled": True}, 204, "PATCH")
        api("extensions/" + extension_id, {"enabled": False}, 204, "PATCH")
        register(client, seq + 3, 403, domain="new.sip.test", password=NEW_PASSWORD)
print("OpenVOS 管理端与 Digest 注册验证通过")
