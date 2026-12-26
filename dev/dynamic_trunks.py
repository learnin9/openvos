"""隔离网络内模拟共享公网地址、不同映射端口的 PBX 和 FXO 网关。"""
import re
import select
import socket
import time
from uuid import uuid4

from smoke import media, receive, relay_port, respond, sdp, send, udp


def private_sdp(sock):
    return sdp(sock.getsockname()[1]).replace("127.0.0.1", "192.168.20.51")


def check_dynamic_trunks(api, account, register, digest_header, password, replacement):
    def create(data):
        api("trunks", data, 201)
        row = api("access")["trunks"][0]
        assert not row["sourceIp"] and not row["gatewayIp"] and "registrationKey" not in row
        return row["id"]

    base = dict(accessMode="dynamic", registerDomain="sip.test", password=password, maxCalls=1,
                allowSend=True, allowReceive=True)
    fxo = dict(base, kind="carrier", code="动态FXO", registerUser="fxo01")
    pbx = dict(base, kind="customer", code="动态PBX", registerUser="6001", accountId=account,
               plan=dict(customerOutbound=True, outCalled="999:021"))
    api("trunks", dict(fxo, password=""), 400)
    api("trunks", dict(fxo, registerUser="1001"), 400)
    # 切换模式时应回收旧订户，失败的改名不能影响另一条中继。
    temp = dict(fxo, code="临时中继", registerUser="test-gateway", allowSend=False, allowReceive=False)
    temp_path = "trunks/" + create(temp)
    fixed = dict(code=temp["code"], kind="carrier", sourceIp="192.0.2.88", sourcePort=5060, sourceProto="udp",
                 gatewayIp="192.0.2.88", gatewayPort=5060, gatewayProto="udp")
    api(temp_path, fixed, 204, "PUT")
    api(temp_path, temp, 204, "PUT")
    api(temp_path, dict(temp, registerUser="test-renamed", password=""), 400, "PUT")
    api(temp_path, dict(temp, registerUser="test-renamed"), 204, "PUT")
    api(temp_path, status=204, method="DELETE")
    api("trunks", dict(temp, registerUser="test-renamed"), 201)
    api("trunks/" + api("access")["trunks"][0]["id"], status=204, method="DELETE")
    before = api("dashboard/access")
    carrier = create(fxo)
    assert api("dashboard/access") == dict(before, carrierTrunks=before["carrierTrunks"] + 1, dynamicCarriers=1)
    api("trunks", dict(fxo, code="重复账号"), 409)
    customer = create(pbx)
    configured = dict(before, customerTrunks=before["customerTrunks"] + 1, dynamicCustomers=1,
                      carrierTrunks=before["carrierTrunks"] + 1, dynamicCarriers=1)
    assert api("dashboard/access") == configured
    path = "trunks/" + customer
    cost = next(g["id"] for g in api("access")["rateGroups"] if g["name"] == "落地价")
    api("rate-bindings/" + carrier, dict(target="carrier", groupId=cost), 204, "PUT")
    api("outbound", dict(accountId=account, prefix="777", priority=1, targetTrunkId=carrier, enabled=True), 201)
    api("inbound", dict(accountId=account, sourceTrunkId=carrier, did="999123", targetTrunkId=customer, enabled=True), 201)

    def status(tid):
        return api("trunks/options").get(tid, {}).get("registration")

    def via(sock):
        ip, port = sock.getsockname()
        return f"Via: SIP/2.0/UDP {ip}:{port};branch=z9hG4bK{uuid4().hex}"

    def invite(sock, user, secret, called, call, expected=None):
        uri = f"sip:{called}@127.0.0.1"
        headers = ["From: <sip:88001@pbx.test>;tag=src", f"To: <{uri}>",
                   "Call-ID: dynamic-" + call, "Max-Forwards: 70", "Contact: <sip:88001@192.168.20.1:5060>"]
        challenge = None
        for seq in (1, 2):
            branch = via(sock)
            auth = []
            if challenge:
                auth = [digest_header("Proxy-Authorization", "INVITE", uri, "sip.test", secret, "MD5", challenge, user)]
            send(sock, [f"INVITE {uri} SIP/2.0", branch, f"CSeq: {seq} INVITE", *headers, *auth], private_sdp(a))
            def ack(res):
                send(sock, [f"ACK {uri} SIP/2.0", branch, f"CSeq: {seq} ACK", headers[0],
                            re.search(r"^To: .*", res, re.M)[0].rstrip(), *headers[2:4]])
            if seq == 2 and not expected:
                return ack
            res = receive(sock, "SIP/2.0 " + str(407 if seq == 1 else expected))
            ack(res)
            if seq == 1:
                challenge = next(line for line in res.splitlines() if line.startswith("Proxy-Authenticate:"))

    def connect(caller, callee, req):
        respond(callee, req, body=private_sdp(b))
        answer = receive(caller, "SIP/2.0 200")
        contact = re.search(r"^Contact: <([^>]+)>", answer, re.M)[1]
        assert f"@127.0.0.1:{callee.getsockname()[1]}" in contact
        route = re.search(r"^Record-Route: (.+)\r$", answer, re.M)[1]
        dialog = [line for line in answer.splitlines() if line.startswith(("From:", "To:", "Call-ID:"))]
        dialog += ["Route: " + route, "Max-Forwards: 70"]
        send(caller, [f"ACK {contact} SIP/2.0", via(caller), "CSeq: 2 ACK", *dialog])
        receive(callee, "ACK ")
        media(a, b, relay_port(answer), relay_port(req), 1)
        media(b, a, relay_port(req), relay_port(answer), 1)
        send(caller, [f"BYE {contact} SIP/2.0", via(caller), "CSeq: 3 BYE", *dialog])
        respond(callee, receive(callee, "BYE "))
        receive(caller, "SIP/2.0 200")

    with udp() as gateway, udp() as old, udp() as client, udp() as a, udp() as b:
        assert not status(carrier) and not status(customer)
        register(gateway, 1, 401, user="fxo01", password=replacement)
        register(gateway, 3, 200, user="fxo01", contact="192.168.1.50:5060")
        register(gateway, 5, 403, user="6001")
        api("trunks", dict(fixed, sourceIp="127.0.0.1", sourcePort=gateway.getsockname()[1]), 400)
        register(old, 1, 200, user="6001", contact="192.168.1.51:5060")
        assert status(customer)["port"] == old.getsockname()[1]
        register(client, 3, 200, user="6001", contact="192.168.1.51:5060")
        loc = status(customer)
        assert loc["ip"] == "127.0.0.1" and loc["port"] == client.getsockname()[1] and loc["proto"] == "udp", loc
        assert abs(loc["registeredAt"] - time.time()) < 5 and loc["expiresAt"] > time.time(), loc
        assert api("dashboard/access") == dict(configured, registeredTrunks=2)
        # 位置尚有效时，关闭两个方向的中继仍算配置，列表和总览均不再显示已注册。
        api(path, dict(allowSend=False, allowReceive=False), 204, "PATCH")
        assert status(customer) and api("dashboard/access") == dict(configured, registeredTrunks=1)
        api(path, dict(allowSend=True), 204, "PATCH")
        assert api("dashboard/access") == dict(configured, registeredTrunks=2)
        api(path, dict(pbx, password=""), 204, "PUT")
        invite(client, "6001", replacement, "777123", "bad", 407)
        invite(client, "fxo01", password, "777123", "mismatch", 403)
        api("accounts/" + account + "/credit-limit", dict(creditLimit="0"), 204, "PUT")
        invite(client, "6001", password, "777123", "credit", 402)
        api("accounts/" + account + "/credit-limit", dict(creditLimit="2"), 204, "PUT")
        invite(client, "6001", password, "777123", "out")
        req = receive(gateway, f"INVITE sip:777123@127.0.0.1:{gateway.getsockname()[1]};transport=udp")
        assert "From: <sip:88001@" in req and "Authorization:" not in req
        respond(gateway, req, "180 Ringing")
        receive(client, "SIP/2.0 180")
        invite(client, "6001", password, "777123", "limit", "480 over limit")
        connect(client, gateway, req)
        api(path, dict(pbx, password=replacement), 204, "PUT")
        assert not status(customer)
        assert api("dashboard/access")["registeredTrunks"] == 1
        invite(gateway, "fxo01", password, "999123", "offline", 404)
        register(client, 5, 401, user="6001")
        register(client, 7, 200, user="6001", password=replacement, contact="192.168.1.51:5060")
        invite(gateway, "fxo01", password, "999123", "in")
        req = receive(client, f"INVITE sip:021123@127.0.0.1:{client.getsockname()[1]};transport=udp")
        assert "From: <sip:88001@" in req and "Authorization:" not in req
        assert not select.select([old], [], [], 0)[0]
        connect(gateway, client, req)
        api("accounts/" + account, dict(enabled=False), 204, "PATCH")
        register(client, 9, 403, user="6001", password=replacement)
        invite(gateway, "fxo01", password, "999123", "disabled", 404)
        api("accounts/" + account, dict(enabled=True), 204, "PATCH")
        register(client, 11, 200, user="6001", expires=0, password=replacement, contact="192.168.1.51:5060")
        assert not status(customer)
        with socket.create_connection(("127.0.0.1", 5060), timeout=3) as tcp, tcp.makefile("rb") as stream:
            tcp_register(tcp, stream, digest_header, replacement, 1, 120)
            loc = status(customer)
            assert loc and loc["proto"] == "tcp" and loc["port"] == tcp.getsockname()[1], loc
            ack = invite(gateway, "fxo01", password, "999123", "tcp")
            req = tcp_receive(stream)
            assert req.startswith(f"INVITE sip:021123@127.0.0.1:{loc['port']};transport=tcp"), req
            response = ["SIP/2.0 486 Busy Here"]
            for line in req.splitlines():
                if line.startswith(("Via:", "From:", "To:", "Call-ID:", "CSeq:")):
                    response.append(line + (";tag=tcp" if line.startswith("To:") else ""))
            tcp_send(tcp, response)
            assert tcp_receive(stream).startswith("ACK ")
            ack(receive(gateway, "SIP/2.0 486"))
            tcp_register(tcp, stream, digest_header, replacement, 3, 0)
            assert not status(customer)
        gateway.settimeout(24)
        respond(gateway, receive(gateway, "OPTIONS "))
        register(gateway, 7, 200, user="fxo01", expires=0, contact="192.168.1.50:5060")
        assert not status(carrier)
        register(client, 13, 200, user="6001", expires=2, password=replacement)
        expires = status(customer)["expiresAt"]
        assert expires - time.time() < 4
        time.sleep(max(0, expires - time.time()) + 0.1)
        assert not status(customer)
        assert api("dashboard/access")["registeredTrunks"] == 0
    print("动态中继注册、地址更新、双向鉴权、改密、路由、并发、双向媒体、TCP 复用、保活、注销及过期通过")


def tcp_send(sock, lines):
    sock.sendall(("\r\n".join(lines) + "\r\nContent-Length: 0\r\n\r\n").encode())


def tcp_receive(stream):
    lines = []
    while True:
        line = stream.readline()
        assert line, "TCP 连接意外断开"
        if line == b"\r\n":
            break
        lines.append(line.decode().strip())
    head = "\r\n".join(lines)
    stream.read(int(re.search(r"Content-Length: *(\d+)", head, re.I)[1]))
    return head


def tcp_register(sock, stream, digest_header, secret, seq, expires):
    uri = "sip:127.0.0.1"
    auth = []
    for i in range(2):
        tcp_send(sock, [f"REGISTER {uri} SIP/2.0",
                        f"Via: SIP/2.0/TCP 192.168.20.51:5060;branch=z9hG4bK{uuid4().hex}",
                        "From: <sip:6001@sip.test>;tag=tcp", "To: <sip:6001@sip.test>",
                        "Call-ID: dynamic-tcp-reg", f"CSeq: {seq+i} REGISTER", "Max-Forwards: 70",
                        f"Contact: <sip:6001@192.168.20.51:5060;transport=tcp>;expires={expires}", *auth])
        reply = tcp_receive(stream)
        if i == 0:
            assert reply.startswith("SIP/2.0 401"), reply
            auth = [digest_header("Authorization", "REGISTER", uri, "sip.test", secret, "MD5", reply, "6001")]
        else:
            assert reply.startswith("SIP/2.0 200"), reply
