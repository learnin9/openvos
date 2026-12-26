"""一次性容器内验证 Go、MariaDB 和 OpenSIPS 4.x 的注册链路。"""
import sys
import csv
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
from contextlib import closing, contextmanager
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timedelta, timezone
from urllib.parse import urlencode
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


def check_fonts(page, html):
    # 容器内没有前端目录或外网，从实际页面引用的样式表逐一验证嵌入字体。
    fonts = set()
    for path in re.findall(r'href="(/_next/static/[^"]+\.css)"', html):
        page.request("GET", path)
        response = page.getresponse()
        assert response.status == 200, path
        css = response.read().decode()
        assert "fonts.googleapis.com" not in css and "fonts.gstatic.com" not in css
        fonts.update(re.findall(r'/_next/static/media/[\w.-]+\.woff2', css))
    assert {path.rsplit("/", 1)[1].split(".")[0] for path in fonts} == {
        "inter-latin", "jetbrains-mono-latin", "openvos-han-ui", "openvos-han-common", "openvos-han-extended",
    }
    for path in fonts:
        page.request("GET", path)
        font = page.getresponse()
        assert font.status == 200 and font.getheader("Content-Type") == "font/woff2", path
        assert "immutable" in font.getheader("Cache-Control", "")
        assert font.read().startswith(b"wOF2")
    page.request("GET", "/_next/static/media/missing.woff2")
    missing = page.getresponse()
    assert missing.status == 404 and missing.getheader("Cache-Control") == "no-store"
    missing.read()


def check_page(host="127.0.0.1"):
    page = http.client.HTTPConnection(host, 8080, timeout=4)
    page.request("GET", "/")
    index = page.getresponse()
    assert index.status == 200
    assert index.getheader("Cache-Control") == "no-store"
    html = index.read().decode()
    check_fonts(page, html)
    favicon = re.search(r'<link[^>]*rel="icon"[^>]*href="(/favicon\.ico\?v=([0-9a-f]{8}))"', html)
    assert favicon
    asset = re.search(r'src="(/_next/static/[^"]+\.js)"', html)[1]
    page.request("GET", asset)
    script = page.getresponse()
    assert script.status == 200 and script.read()
    for path, signature in [
        (favicon[1], b"\x00\x00\x01\x00"),
        ("/openvos-badge.svg", b"<svg"),
        ("/openvos-logo.png", b"\x89PNG\r\n\x1a\n"),
        ("/fonts/OFL-Inter.txt", b"Copyright"),
        ("/fonts/OFL-SourceHanSans.txt", b"Copyright"),
        ("/fonts/OFL-JetBrainsMono.txt", b"Copyright"),
    ]:
        page.request("GET", path)
        asset = page.getresponse()
        body = asset.read()
        assert asset.status == 200 and body.startswith(signature), path
        if path == favicon[1]:
            assert hashlib.sha256(body).hexdigest().startswith(favicon[2])
    page.close()


def check_recharges(aid):
    credit = dict(accountId=aid, amount="12.000001", reference="ORDER-0001", note="人工入账")
    api("recharges", credit, 401, login=False)
    api("recharges", dict(credit, amount="0"), 400)
    api("recharges", dict(credit, amount="0.0000001"), 400)
    api("recharges", dict(credit, amount="-1"), 400)
    api("recharges", dict(credit, accountId="99999"), 404)
    api("recharges", dict(credit, operator="other"), 400)
    with ThreadPoolExecutor(max_workers=4) as pool:
        results = list(pool.map(lambda _: api("recharges", credit), range(4)))
        assert sum(r["replayed"] for r in results) == 3, results
        assert len({r["entry"]["id"] for r in results}) == 1
        list(pool.map(lambda i: api("recharges", dict(credit, amount="0.01", reference=f"NEXT-{i}")), range(4)))
    api("recharges", dict(credit, amount="13"), 409)
    assert api("access")["accounts"][0]["balance"] == "12.040001"
    rows = api("recharges?accountId=" + aid)["rows"]
    assert len(rows) == 5 and rows[0]["balanceAfter"] == "12.040001" and rows[-1]["balanceBefore"] == "0", rows
    assert all(a["balanceBefore"] == b["balanceAfter"] for a, b in zip(rows, rows[1:]))
    assert api("recharges?reference=ORDER-0001")["rows"] == [rows[-1]]
    assert api("recharges?before=" + rows[0]["id"])["rows"] == rows[1:]
    assert rows[-1]["operator"] == "admin" and rows[-1]["note"] == "人工入账"


def provision():
    api("access", status=401, login=False)
    account = dict(code="A01", name="测试账户", billingMode="prepaid", enabled=True)
    api("accounts", account, 201)
    api("accounts", account, 409)
    aid = api("access")["accounts"][0]["id"]
    assert api("access")["accounts"][0]["balance"] == "0"
    check_recharges(aid)
    phone = dict(accountId=aid, username="1001", domain="SIP.TEST", password=PASSWORD, enabled=True, maxCalls=2)
    api("extensions", dict(phone, maxCalls=-1), 400)
    api("extensions", phone, 201)
    api("extensions", phone, 409)
    api("extensions", dict(phone, username="1002"), 409)
    assert len(api("access")["extensions"]) == 1
    extension = api("access")["extensions"][0]
    assert extension["domain"] == "sip.test" and not extension["online"] and extension["maxCalls"] == 2
    edit = f"extensions/{extension['id']}"
    del phone["password"]
    phone["maxCalls"] = 1
    api(edit, phone, 204, "PUT")
    api(edit, dict(phone, domain="new.sip.test"), 400, "PUT")
    api(edit, dict(phone, username="1002", password=NEW_PASSWORD), 409, "PUT")
    assert api("access")["extensions"][0] == dict(extension, maxCalls=1)
    trunk = dict(code="GW1", kind="carrier", sourceIp="127.0.0.3", sourcePort=5070, sourceProto="udp",
                 gatewayIp="127.0.0.4", gatewayPort=5080, gatewayProto="udp", allowSend=True, allowReceive=True)
    api("trunks", dict(trunk, maxCalls=65536), 400)
    legacy, = api("access")["trunks"]
    assert legacy["accessMode"] == "fixed" and all(legacy[k] == v for k, v in trunk.items()), legacy
    api("trunks", dict(trunk, code="重复静态来源"), 409)
    for code in ("", "上海 电信", "上海/电信", "沪" * 33):
        api("trunks", dict(trunk, code=code, sourcePort=5071), 400)
    backup_code = "备用落地-" + "𠮷" * 27
    api("trunks", dict(trunk, code=backup_code, sourcePort=5071, gatewayPort=5081), 201)
    api("trunks", dict(trunk, code=backup_code, sourcePort=5072), 409)
    second, first = api("access")["trunks"]
    assert second["code"] == backup_code
    assert first["sourceIp"] == "127.0.0.3" and first["gatewayIp"] == "127.0.0.4" and first["maxCalls"] == 0
    assert (second["sourcePort"], second["gatewayPort"]) == (5071, 5081)
    second_edit = "trunks/" + second["id"]
    second_config = dict(trunk, code="GW2", sourcePort=5071, gatewayPort=5081)
    api(second_edit, dict(second_config, kind="customer", accountId=aid), 204, "PUT")
    assert api("access")["trunks"][0]["accountId"] == aid
    api(second_edit, second_config, 204, "PUT")
    assert api("access")["trunks"][0]["accountId"] is None
    api("trunks", dict(trunk, code="PBX1", kind="customer", accountId=aid, maxCalls=1,
                       sourceIp="127.0.0.6", gatewayIp="127.0.0.6", gatewayPort=5090), 201)
    customer = api("access")["trunks"][0]
    assert customer["accountId"] == aid and customer["maxCalls"] == 1
    assert api("dashboard/access") == dict(extensions=1, registeredExtensions=0, registeredTrunks=0,
        customerTrunks=1, dynamicCustomers=0, carrierTrunks=2, dynamicCarriers=0)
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
    check_rates(aid, customer["id"], first["id"])
    check_carrier_accounts(aid, first, second, customer)
    check_route_edits(first, second, customer)
    return aid, extension["id"]


def check_carrier_accounts(account, first, second, customer):
    groups = {g["name"]: g["id"] for g in api("access")["rateGroups"]}
    default = dict(name="上家甲", number="00123", rateGroupId=groups["落地价"])
    api("carrierAccounts", default, 201)
    api("carrierAccounts", default, 409)
    api("carrierAccounts", dict(default, rateGroupId=groups["账户价"]), 400)
    api("carrierAccounts", dict(default, name="上家乙"), 201)
    carrier_account = next(a for a in api("access")["carrierAccounts"] if a["name"] == "上家甲")
    assert carrier_account["enabled"] and not carrier_account["checkBalance"]
    assert carrier_account["balance"] == carrier_account["creditLimit"] == "0"
    assert carrier_account["billingMode"] == "postpaid" and carrier_account["alertThreshold"] is None
    target = dict(carrierAccountId=carrier_account["id"])
    api(f"trunks/{customer['id']}/carrier-account", target, 404, "PUT")
    api(f"trunks/{first['id']}/carrier-account", dict(carrierAccountId="999999"), 400, "PUT")
    for trunk in (first, second):
        api(f"trunks/{trunk['id']}/carrier-account", target, 204, "PUT")
    api("rate-bindings/" + first["id"], dict(target="carrier", clear=True), 204, "PUT")
    quote = dict(accountId=account, carrierId=first["id"], called="010123", caller="1001", durationMs=61000)
    assert api("quote", quote)["cost"]["amount"] == "0.1"
    api("rateGroups", dict(kind="cost", name="中继专用价", enabled=True), 201)
    override = api("access")["rateGroups"][0]["id"]
    api("rates", dict(groupId=override, calledPrefix="", callerPrefix="", firstSeconds=60,
                      nextSeconds=60, firstPrice="0.07", nextPrice="0.07", enabled=True), 201)
    api("rate-bindings/" + second["id"], dict(target="carrier", groupId=override), 204, "PUT")
    assert api("quote", dict(quote, carrierId=second["id"]))["cost"]["amount"] == "0.14"
    snapshot = api("access")
    assert sum(t["carrierAccountId"] == carrier_account["id"] for t in snapshot["trunks"]) == 2


def check_route_edits(first, second, customer):
    account = dict(code="广州电信-A02", name="另一账户", billingMode="postpaid", enabled=True)
    for invalid in ("", "广州 电信", "广州/电信", "广" * 65):
        api("accounts", dict(account, code=invalid), 400)
    api("accounts", account, 201)
    api("accounts", account, 409)
    snapshot = api("access")
    assert snapshot["accounts"][0]["code"] == account["code"]
    other = snapshot["accounts"][0]["id"]
    to_customer, to_phone = snapshot["inbound"]
    path = "inbound/" + to_phone["id"]
    api(path, dict(to_phone, did=to_customer["did"]), 409, "PUT")
    api(path, dict(to_phone, sourceTrunkId=customer["id"]), 400, "PUT")
    api(path, dict(to_phone, accountId=other), 400, "PUT")
    api("inbound/9999", to_phone, 404, "PUT")
    assert api("access")["inbound"] == snapshot["inbound"]
    changed = dict(accountId=to_phone["accountId"], sourceTrunkId=second["id"], did="001234",
                   targetTrunkId=customer["id"], enabled=False)
    api(path, changed, 204, "PUT")
    assert api("access")["inbound"] == [to_customer, dict(changed, id=to_phone["id"], extensionId=None)]
    api(path, dict(changed, enabled=True), 204, "PUT")
    conn = http.client.HTTPConnection("127.0.0.1", 8080, timeout=4)
    conn.request("GET", f"/internal/trunks/inbound/udp/{second['sourceIp']}/{second['sourcePort']}/001234")
    response = conn.getresponse()
    assert response.status == 200 and response.read().startswith(b"trunk|sip:001234@127.0.0.6:5090")
    conn.close()
    api(path, to_phone, 204, "PUT")
    assert api("access")["inbound"] == snapshot["inbound"]

    route = next(r for r in snapshot["outbound"] if r["priority"] == 2)
    path = "outbound/" + route["id"]
    api(path, dict(route, priority=1), 409, "PUT")
    api(path, dict(route, targetTrunkId=customer["id"]), 400, "PUT")
    api("outbound/9999", route, 404, "PUT")
    assert api("access")["outbound"] == snapshot["outbound"]
    changed = dict(accountId=other, prefix="001", priority=0, targetTrunkId=first["id"], enabled=False)
    api(path, changed, 204, "PUT")
    assert api("access")["outbound"][0] == dict(changed, id=route["id"])
    number = dict(accountId=other, number="001234")
    api("preview", number, 404)
    api(path, dict(changed, enabled=True), 204, "PUT")
    assert api("preview", number) == dict(code="GW1-EDIT", prefix="001", priority=0)
    api(path, route, 204, "PUT")
    api(path, route, 204, "PUT")
    assert api("access")["outbound"] == snapshot["outbound"]


def check_rates(account, customer, carrier):
    for kind, name in [("sale", "账户价"), ("cost", "落地价"), ("sale", "客户中继价")]:
        api("rateGroups", dict(kind=kind, name=name, enabled=True), 201)
    override, cost, sale = [g["id"] for g in api("access")["rateGroups"]]
    rule = dict(groupId=sale, calledPrefix="", callerPrefix="", firstSeconds=6,
                nextSeconds=6, firstPrice="0.012", nextPrice="0.012", enabled=True)
    api("rates", rule, 201)
    api("rates", rule, 409)
    api("rates", dict(rule, groupId=cost, firstSeconds=60, nextSeconds=60,
                      firstPrice="0.05", nextPrice="0.05"), 201)
    api("rates", dict(rule, groupId=override, firstPrice="0", nextPrice="0"), 201)
    api("rate-bindings/" + account, dict(target="account", groupId=cost), 400, "PUT")
    api("rate-bindings/" + account, dict(target="account", groupId=sale), 204, "PUT")
    quote = dict(accountId=account, customerId=customer, carrierId=carrier,
                 called="010123", caller="1001", durationMs=61000)
    api("quote", quote, 400)
    api("rate-bindings/" + carrier, dict(target="carrier", groupId=cost), 204, "PUT")
    snapshot = api("access")
    assert snapshot["accounts"][0]["rateGroupId"] == sale
    assert next(t for t in snapshot["trunks"] if t["id"] == carrier)["rateGroupId"] == cost
    result = api("quote", quote)
    assert result["sale"]["seconds"] == 66 and result["sale"]["amount"] == "0.132", result
    assert result["cost"]["seconds"] == 120 and result["profit"] == "0.032", result
    api("rate-bindings/" + customer, dict(target="customer", groupId=override), 204, "PUT")
    assert api("quote", quote)["profit"] == "-0.1"
    api("rate-bindings/" + customer, dict(target="customer", clear=True), 204, "PUT")
    for called, caller, price in [("", "1001", "1"), ("010", "", "2"), ("010", "10", "3"), ("010", "100", "4")]:
        api("rates", dict(rule, calledPrefix=called, callerPrefix=caller, firstPrice=price), 201)
    specific = api("access")["rates"][0]
    assert api("quote", quote)["sale"]["amount"] == "4.12"
    api("rates/" + specific["id"], dict(specific, enabled=False), 204, "PUT")
    assert api("quote", quote)["sale"]["amount"] == "3.12"
    api("rateGroups/" + sale, dict(enabled=False), 204, "PATCH")
    api("quote", quote, 400)
    api("rateGroups/" + sale, dict(enabled=True), 204, "PATCH")
    assert api("calls")["rows"] == []


def check_carrier_options(client):
    api("trunks", dict(code="GW-TCP", kind="carrier", sourceIp="127.0.0.3", sourcePort=5073, sourceProto="tcp",
                       gatewayIp="127.0.0.4", gatewayPort=5083, gatewayProto="tcp", allowSend=True), 201)
    for code, source, target in [("GW-TIMEOUT", 5074, 5084), ("GW-202", 5076, 5085), ("GW-503", 5077, 5086)]:
        api("trunks", dict(code=code, kind="carrier", sourceIp="127.0.0.3", sourcePort=source, sourceProto="udp",
                           gatewayIp="127.0.0.4", gatewayPort=target, gatewayProto="udp", allowSend=True), 201)
    ids = {t["code"]: t["id"] for t in api("access")["trunks"]}
    assert all(sample == {} for sample in api("trunks/options").values())
    # 先升级管理端时，旧版 OpenSIPS 仍须拿到原始 SIP URI 列表。
    with closing(http.client.HTTPConnection("127.0.0.1", 8080, timeout=4)) as conn:
        conn.request("GET", "/internal/trunks/probes")
        targets = conn.getresponse().read().decode().split("|")
        conn.request("GET", "/internal/trunks/probes?source=1")
        sources = conn.getresponse().read().decode().split("|")
        assert sorted(sources) == sorted(uri + "~127.0.0.1" for uri in targets), sources
    with (socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as carrier,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as other_ip,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as other_port,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as other_proto,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as gateway,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as disabled_gateway,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as silent_gateway,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as accepted_gateway,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as unavailable_gateway,
          socket.socket(socket.AF_INET, socket.SOCK_STREAM) as tcp_carrier,
          socket.socket(socket.AF_INET, socket.SOCK_STREAM) as tcp_gateway):
        carrier.bind(("127.0.0.3", 5075))
        other_ip.bind(("127.0.0.5", 5075))
        other_port.bind(("127.0.0.3", 5070))
        other_proto.bind(("127.0.0.3", 5073))
        gateway.bind(("127.0.0.4", 5082))
        disabled_gateway.bind(("127.0.0.4", 5081))
        silent_gateway.bind(("127.0.0.4", 5084))
        accepted_gateway.bind(("127.0.0.4", 5085))
        unavailable_gateway.bind(("127.0.0.4", 5086))
        tcp_gateway.bind(("127.0.0.4", 5083))
        tcp_gateway.listen(1)
        tcp_gateway.settimeout(5)
        carrier.settimeout(2)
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

        def udp_probe(sock):
            sock.settimeout(5)
            packet, peer = sock.recvfrom(16384)
            assert peer[1] == 5060, peer
            probe = packet.decode()
            target = f"sip:127.0.0.4:{sock.getsockname()[1]};transport=udp"
            assert probe.startswith(f"OPTIONS {target} SIP/2.0\r\n"), probe
            assert "Via: SIP/2.0/UDP 127.0.0.1:5060;branch=" in probe, probe
            assert f"To: <{target}>\r\n" in probe and "From: <sip:openvos@127.0.0.1>;tag=" in probe, probe
            assert re.search(r"\r\nCSeq: \d+ OPTIONS\r\n", probe) and probe.endswith("\r\n\r\n"), probe
            return probe

        def probe_result(code):
            status = api("trunks/options")
            if not status[ids[code]].get("outbound"):
                raise TimeoutError(f"未记录 {code} 的 OPTIONS 探测结果")
            return status

        probe = udp_probe(gateway)
        for reply in ("100 Trying", "200 OK", "200 OK"):
            respond(gateway, probe, reply)
        respond(accepted_gateway, udp_probe(accepted_gateway), "202 Accepted")
        rejected = udp_probe(unavailable_gateway)
        respond(unavailable_gateway, rejected, "503 Service Unavailable")
        # 失败已上报后，同一事务的迟到 200 不能将中继改为正常。
        assert wait_ready(lambda: probe_result("GW-503"))[ids["GW-503"]] == dict(outbound="failed")
        respond(unavailable_gateway, rejected, "200 OK")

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
                assert any(line.startswith(b"Via: SIP/2.0/TCP 127.0.0.1:5060;branch=") for line in headers), headers
                assert any(line.startswith(b"From: <sip:openvos@127.0.0.1>;tag=") for line in headers), headers
                connection.sendall(b"SIP/2.0 200 OK\r\n" + b"".join(headers) + b"Content-Length: 0\r\n\r\n")
        assert not select.select([disabled_gateway], [], [], 0.2)[0], "收到已关闭送话中继的探测"

        status = wait_ready(lambda: probe_result("GW-TIMEOUT"))
        assert status[ids["GW1-EDIT"]] == dict(inbound="ok", outbound="ok"), status
        assert status[ids["GW-TCP"]] == dict(inbound="ok", outbound="ok"), status
        for code in ("GW-TIMEOUT", "GW-202", "GW-503"):
            assert status[ids[code]] == dict(outbound="failed"), status
        assert status[ids["GW2"]] == {} and ids["PBX1"] not in status, status
        # 临时应答、重复 200 和同时触发两个回调的 503 都只应留下一个最终结果。
        with open("/tmp/opensips.log", encoding="utf-8") as log:
            results = re.findall(r"运营商 OPTIONS sip:127\.0\.0\.4:(\d+);transport=udp code=(\d+)", log.read())
        assert sorted(results) == [("5082", "200"), ("5084", "408"), ("5085", "202"), ("5086", "503")], results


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
        denied = api("calls?includeRejected=1&direction=inbound&outcome=in_route&called=99999&summary=1")
        assert len(denied["rows"]) == denied["totals"]["count"] == 1 and denied["totals"]["rated"] == 0, denied
        row = denied["rows"][0]
        assert row["rejected"] and row["carrier"] == "GW1-EDIT" and "flow" not in row, row
        analysis = api("calls/" + row["id"] + "/analysis")
        assert "99999" in analysis["flow"]["problem"] and analysis["relayedAt"] is None and analysis["sourceTrunkId"] == carrier_id, analysis
        api("calls/" + row["id"] + "/analysis", status=401, login=False)
        request(carrier, "INVITE", 1, uri="sip:abc@127.0.0.1", call="bad-did")
        receive(carrier, "SIP/2.0 404")
        wait_ready(lambda: api("calls?includeRejected=1&direction=inbound&outcome=invalid_number&called=abc")["rows"])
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
            live = api("calls/live?page=1&size=10")
            assert live["connected"] == 1, live
            assert api("dashboard/live") == {"connected": 1, "early": 0}
            assert live["pagination"]["page"] == 1 and live["pagination"]["total"] >= len(live["calls"]), live
            monitored = [row for row in live["calls"] if row["callId"] == call]
            assert len(monitored) == 1 and monitored[0]["status"] == "connected", live
            assert monitored[0]["startedAt"] and monitored[0]["answeredAt"] and monitored[0]["direction"] == "inbound", live
            to_caller, to_callee = relay_port(invite), relay_port(reply)
            media(caller_rtp, callee_rtp, to_callee, to_caller, 1)
            media(callee_rtp, caller_rtp, to_caller, to_callee, 1)
            if target is phone:
                branch = uuid4().hex
                request(carrier, "INVITE", 1, f"sip:{did}@127.0.0.1", call="limit-connected", branch=branch, body=offer)
                assert_over_limit(receive(carrier, "SIP/2.0 480"))
                request(carrier, "ACK", 1, f"sip:{did}@127.0.0.1", call="limit-connected", branch=branch, tagged=True)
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
            live = api("calls/live")
            assert live["connected"] == 0 and all(row["callId"] != call for row in live["calls"]), live

        did_uri = "sip:010123@127.0.0.1"
        phone_uri = "sip:1001@127.0.0.2:5064"
        branch = uuid4().hex
        request(carrier, "INVITE", 1, did_uri, call="cancel-inbound", branch=branch, body=offer)
        invite = receive(phone, f"INVITE {phone_uri} SIP/2.0")
        respond(phone, invite, "180 Ringing")
        receive(carrier, "SIP/2.0 180")
        ringing = api("calls/live")
        assert api("dashboard/live") == {"connected": 0, "early": 1}
        assert ringing["early"] == 1 and any(row["status"] == "ringing" for row in ringing["calls"]), ringing
        request(carrier, "CANCEL", 1, did_uri, call="cancel-inbound", branch=branch)
        cancel = receive(phone, f"CANCEL {phone_uri} SIP/2.0")
        respond(phone, cancel)
        receive(carrier, "SIP/2.0 200")
        respond(phone, invite, "487 Request Terminated")
        receive(phone, f"ACK {phone_uri} SIP/2.0")
        receive(carrier, "SIP/2.0 487")
        request(carrier, "ACK", 1, did_uri, call="cancel-inbound", branch=branch, tagged=True)
        assert not ng("list")["calls"], "取消后 RTPengine 会话未释放"

        branch = uuid4().hex
        request(carrier, "INVITE", 1, did_uri, call="busy-extension", branch=branch, body=offer)
        invite = receive(phone, f"INVITE {phone_uri} SIP/2.0")
        respond(phone, invite, "486 Busy Here")
        receive(phone, f"ACK {phone_uri} SIP/2.0")
        receive(carrier, "SIP/2.0 486")
        request(carrier, "ACK", 1, did_uri, call="busy-extension", branch=branch, tagged=True)

        register(phone, seq, 200, expires=0)
        request(carrier, "INVITE", 1, did_uri, call="offline-extension", body=offer)
        receive(carrier, "SIP/2.0 480 Extension Unavailable")
        def completed_calls():
            rows = api("calls?direction=inbound")["rows"]
            if len(rows) != 6 or not all(c["endedAt"] for c in rows) or sum(bool(c["answeredAt"]) for c in rows) != 2:
                raise TimeoutError(rows)
            return rows
        try:
            calls = wait_ready(completed_calls)
        except TimeoutError:
            raise AssertionError(api("calls?direction=inbound")["rows"]) from None
        by_call = {c["callId"]: c for c in calls}
        assert by_call["inbound-010123"]["endedBy"] == "callee", calls
        assert by_call["inbound-010123"]["trunkIp"] == "127.0.0.3", calls
        assert by_call["inbound-010124"]["endedBy"] == "caller", calls
        assert by_call["cancel-inbound"]["endedBy"] == "cancelled", calls
        assert by_call["offline-extension"]["sipCode"] == 480, calls
        assert by_call["offline-extension"]["failureReason"] == "offline", calls
        assert by_call["busy-extension"]["sipCode"] == 486, calls
        assert all(c["caller"] == "pbx" and c["account"] == "A01" for c in calls), calls
        assert any(c["called"] == "010123" and c["callId"] == "inbound-010123" and c["direction"] == "inbound" for c in calls), calls
        assert any(c["called"] == "010124" and c["target"] == "PBX1" for c in calls), calls
        assert api("calls?direction=outbound")["rows"] == []
        # 重复应答、冲突的挂断方和迟到的成功响应均不能改写既有事件。
        for call, event in [("inbound-010123", "200"), ("inbound-010123", "caller"), ("busy-extension", "200")]:
            conn = http.client.HTTPConnection("127.0.0.1", 8080, timeout=4)
            conn.request("POST", "/internal/trunks/calls/" + by_call[call]["id"] + "/" + event, call)
            assert conn.getresponse().status == 204
            conn.close()
        assert api("calls?direction=inbound")["rows"] == calls
        register(phone, seq + 2, 200)


def digest_header(header, method, uri, domain, password, algorithm, challenge, user="1001"):
    def digest(value):
        return hashlib.new(DIGEST_ALGORITHMS[algorithm], value.encode()).hexdigest()

    nonce = re.search(r'nonce="([^"]+)"', challenge)[1]
    cnonce = uuid4().hex
    ha1 = digest(f"{user}:{domain}:{password}")
    response = digest(f'{ha1}:{nonce}:00000001:{cnonce}:auth:{digest(method + ":" + uri)}')
    return (f'{header}: Digest username="{user}", realm="{domain}", algorithm={algorithm}, '
            f'nonce="{nonce}", uri="{uri}", qop=auth, nc=00000001, cnonce="{cnonce}", response="{response}"')


def check_inbound_transform(carrier_code):
    with (socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as carrier,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as pbx, udp() as rtp):
        carrier.bind(("127.0.0.3", 5075))
        pbx.bind(("127.0.0.6", 5090))
        carrier.settimeout(2)
        pbx.settimeout(2)
        uri = "sip:8010124@127.0.0.1"
        via = "Via: SIP/2.0/UDP 127.0.0.3:5075;branch=z9hG4bK" + uuid4().hex
        # 来话 To 只有主机和端口。出口补入规整后的被叫，应答仍须恢复原值。
        origin = "sip:88001@127.0.0.3:5075;user=phone"
        to = "sip:127.0.0.1:5060;transport=udp"
        headers = [via, f"From: <{origin}>;tag=carrier", f"To: <{to}>",
                   "Call-ID: inbound-rewrite", "Max-Forwards: 70"]
        identities = ["P-Asserted-Identity", "P-Preferred-Identity", "Remote-Party-ID"]
        send(carrier, [f"INVITE {uri} SIP/2.0"] + headers + ["CSeq: 1 INVITE", f"Contact: <{origin}>"]
             + [f"{name}: <{origin}>" for name in identities], sdp(rtp.getsockname()[1]))
        forwarded = receive(pbx, "INVITE sip:021124@127.0.0.6:5090;transport=udp SIP/2.0")
        assert "From: <sip:66001@127.0.0.3:5075;user=phone>" in forwarded, forwarded
        assert "To: <sip:021124@127.0.0.1:5060;transport=udp>" in forwarded, forwarded
        assert all(name + ":" not in forwarded for name in identities), forwarded
        respond(pbx, forwarded, "486 Busy Here")
        receive(pbx, "ACK ")
        final = receive(carrier, "SIP/2.0 486")
        assert f"From: <{origin}>" in final and f"To: <{to}>" in final, final
        headers[2] = re.search(r"^To: .*", final, re.M)[0].rstrip()
        send(carrier, [f"ACK {uri} SIP/2.0"] + headers + ["CSeq: 1 ACK"])
    row = api("calls?direction=inbound")["rows"][0]
    assert row["carrier"] == carrier_code, row
    assert [row[k] for k in ("caller", "called", "routeCaller", "routeCalled", "sentCaller", "sentCalled")] == [
        "88001", "8010124", "66001", "010124", "66001", "021124"], row


def check_removal(account_id):
    # 只操作隔离库的新配置。用真实管理接口覆盖预检、并发改绑后复检和原生订户回收。
    def create(section, data):
        api(section, data, 201)
        return api("access")[section][0]["id"]

    def blocked(path, *resources):
        view = api(path + "/delete-check")
        assert view["blockers"] and not view.get("unavailable"), view
        assert set(resources) <= {b.get("resource") for b in view["blockers"]}, view
        result = api(path, status=409, method="DELETE")
        assert result["blockers"] == view["blockers"], result
        return result["error"]

    def remove(path):
        check = api(path + "/delete-check")
        assert check["blockers"] == [], check
        api(path + "?revision=" + check["revision"], status=204, method="DELETE")
        api(path, status=404, method="DELETE")

    profile = dict(code="remove-test", name="临时客户", billingMode="prepaid", enabled=False)
    aid = create("accounts", profile)
    owner = "accounts/" + aid
    first = api(owner + "/delete-check")
    assert not first["blockers"] and first["canClose"]
    api(owner + "/closed", dict(closed=True), 204, "PUT")
    assert api("access")["accounts"][0]["closed"]
    api(owner, dict(enabled=True), 404, "PATCH")
    phone = dict(accountId=aid, domain="delete.test", username="01999", password=PASSWORD, enabled=False)
    api("extensions", phone, 400)
    api("recharges", dict(accountId=aid, amount="1", reference="CLOSED-TEST"), 400)
    api(owner + "/closed", dict(closed=False), 204, "PUT")
    assert not api("access")["accounts"][0]["enabled"]
    eid = create("extensions", phone)
    extension = "extensions/" + eid
    api(owner + "?revision=" + first["revision"], status=409, method="DELETE")
    api(owner + "/closed", dict(closed=True), 409, "PUT")
    trunk = dict(code="remove-gw", kind="carrier", sourceIp="127.0.0.8", sourcePort=5089,
                 sourceProto="udp", gatewayIp="127.0.0.8", gatewayPort=5089, gatewayProto="udp")
    assert "历史话单" in api("trunks", dict(trunk, code="上海电信-GW1"), 409)["error"]
    carrier = create("trunks", trunk)
    assert "历史话单" in api("trunks/" + carrier, dict(trunk, code="上海电信-GW1"), 409, "PUT")["error"]
    pbx = create("trunks", dict(trunk, kind="customer", code="remove-pbx", sourcePort=5090, accountId=account_id))
    mapping = dict(customerId=pbx, extensionId=eid, caller="08801", called="0123", enabled=True)
    mid = create("mappings", mapping)
    mpath = "mappings/" + mid
    blocked(mpath)
    api(mpath, dict(enabled=False), 204, "PATCH")
    api(extension, dict(phone, username="01998"), 204, "PUT")
    assert api("access")["mappings"][0]["needsReview"]
    incoming = create("inbound", dict(sourceTrunkId=carrier, accountId=aid, extensionId=eid, did="001", enabled=True))
    blocked("inbound/" + incoming)
    api("inbound/" + incoming, dict(enabled=False), 204, "PATCH")
    forward = create("inbound", dict(sourceTrunkId=carrier, accountId=account_id, targetTrunkId=pbx, did="002", enabled=False))
    route = dict(accountId=aid, targetTrunkId=carrier, prefix="001", priority=1, enabled=True)
    outbound = "outbound/" + create("outbound", route)
    blocked(outbound)
    api(outbound, dict(enabled=False), 204, "PATCH")
    stale = api(outbound + "/delete-check")
    api(outbound, dict(route, prefix="002", enabled=False), 204, "PUT")
    api(outbound + "?revision=" + stale["revision"], status=409, method="DELETE")
    blocked(owner, "extensions", "inbound", "outbound", "mappings")
    blocked(extension, "inbound", "mappings")
    blocked("trunks/" + pbx, "inbound", "mappings")
    blocked("trunks/" + carrier, "inbound", "outbound")
    assert "充值流水" in blocked("accounts/" + account_id, "mappings")
    remove("inbound/" + incoming)
    remove("inbound/" + forward)
    remove(outbound)
    blocked(extension, "mappings")
    remove(mpath)
    remove(extension)
    # 原生订户有残留时，同号同域无法再次开户。
    remove("extensions/" + create("extensions", dict(phone, username="01998")))
    remove("trunks/" + pbx)
    remove("trunks/" + carrier)
    remove(owner)
    entries = api("system/logs?action=delete&resource=accounts&result=success")["rows"]
    assert any(row["targetId"] == aid and "remove-test" in row["detail"] for row in entries)
    print("删除复检、停用路由、跨账户待核对映射、注销恢复、订户回收及日志通过")


def receive_gateway(sock, expected):
    # 出向探测与实呼共用运营商端口，先按正常在线网关应答期间收到的独立探测。
    while sock.recv(8, socket.MSG_PEEK) == b"OPTIONS ":
        respond(sock, receive(sock, "OPTIONS "), "200 OK")
    return receive(sock, expected)


def check_number_transforms(account_id, extension_id):
    assert api("preview/dial", dict(rules="9:", number="9001")) == dict(number="001", line=1, rule="9:")
    assert "第 2 行" in api("preview/dial", dict(rules="9:\n9:0", number=""), 400)["error"]
    snapshot = api("access")
    gw = next(t for t in snapshot["trunks"] if t["code"] == "GW1-EDIT")
    original_code = gw["code"]
    gw["code"] = "上海电信-GW1"
    pbx = next(t for t in snapshot["trunks"] if t["code"] == "PBX1")
    phone = snapshot["extensions"][0]
    gw_path, pbx_path = "trunks/" + gw["id"], "trunks/" + pbx["id"]
    phone_path = "extensions/" + extension_id
    caller = "88001"
    mapping = dict(customerId=pbx["id"], caller=caller, extensionId=extension_id,
                   called="13800000001", enabled=True, note="隔离联调")
    api("mappings", mapping, 201)
    api("mappings", mapping, 409)
    item = api("access")["mappings"][0]
    assert item["accountId"] == account_id and item["username"] == "1001"
    path = "mappings/" + item["id"]
    api(path, dict(mapping, note="编辑映射"), 204, "PUT")
    api("outbound", dict(accountId=account_id, prefix="1", priority=1, targetTrunkId=gw["id"], enabled=True), 201)
    preview = dict(accountId=account_id, customerId=pbx["id"], caller=caller, number="991001")
    api("preview", preview, 400)
    api(phone_path, dict(phone, plan=dict(inCalled="9:?")), 400, "PUT")
    api(phone_path, dict(phone, plan=dict(inCaller="1001:81001", inCalled="9:")), 204, "PUT")
    pbx_plan = dict(customerOutbound=True, mapCaller=True, useExtension=True, billExtension=True,
                    inCalled="9:", outCalled="010:021")
    api(pbx_path, dict(pbx, plan=pbx_plan), 204, "PUT")
    gw_plan = dict(mapCalled=True, inCaller="88:66", inCalled="8:", outCaller="81001:02188880001", outCalled="*:0086*")
    api(gw_path, dict(gw, plan=gw_plan), 204, "PUT")
    with closing(http.client.HTTPConnection("127.0.0.1", 8080, timeout=4)) as conn:
        conn.request("GET", "/internal/trunks/inbound/udp/127.0.0.3/5075/8010124")
        response = conn.getresponse()
        assert response.read().startswith(b"trunk|sip:021124@"), response.status
    check_inbound_transform(gw["code"])
    phone_match = api("preview", dict(accountId=account_id, extensionId=extension_id, number="91001"))
    result = api("preview", preview)
    assert result["original"] == dict(caller=caller, called="991001"), result
    assert result["code"] == gw["code"], result
    assert result["route"] == phone_match["route"] == dict(caller="81001", called="1001"), result
    assert result["sent"] == dict(caller="02188880001", called="008613800000001"), result
    assert result["details"] == dict(received=dict(caller=caller, called="91001"), mapCaller=True,
                                     callerMappingId=item["id"], mappedCaller="1001", billExtension=True, useExtension=True,
                                     mapCalled=True, calledMappingId=item["id"], mappedCalled="13800000001"), result
    assert phone_match["details"] == dict(mapCalled=True, calledMappingId=item["id"], mappedCalled="13800000001"), phone_match
    # 命中停用话机时，入口与出口均须拒绝。未命中时仍可按原号码选路。
    direct = dict(accountId=account_id, number="1001")
    api(phone_path, dict(enabled=False), 204, "PATCH")
    assert "主叫映射" in api("preview", dict(preview, number="91002"), 404)["error"]
    assert "被叫映射" in api("preview?numbers=1", direct, 404)["error"]
    assert "来源话机" in api("preview", dict(direct, extensionId=extension_id), 404)["error"]
    through = api("preview", dict(preview, caller="88002", number="91002"))
    assert through["sent"] == dict(caller="88002", called="00861002"), through
    assert through["details"] == dict(received=dict(caller="88002", called="1002"),
                                      mapCaller=True, mapCalled=True), through
    api(phone_path, dict(enabled=True), 204, "PATCH")
    assert api("preview?numbers=1", direct)["sent"]["called"] == "008613800000001"
    api(path, dict(enabled=False), 204, "PATCH")
    assert api("preview?numbers=1", direct)["sent"]["called"] == "00861001"
    reason = api("preview", preview, 404)["error"]
    assert "主叫 88001 未命中映射" in reason and "路由被叫 91001" in reason, reason
    api(path, dict(enabled=True), 204, "PATCH")
    cost = next(g["id"] for g in snapshot["rateGroups"] if g["name"] == "落地价")
    api("rates", dict(groupId=cost, calledPrefix="0086", callerPrefix="021", firstSeconds=60,
                      nextSeconds=60, firstPrice="0.09", nextPrice="0.09", enabled=True), 201)
    quote = dict(accountId=account_id, customerId=pbx["id"], carrierId=gw["id"],
                 called="991001", caller=caller, durationMs=1000)
    assert api("quote", quote)["cost"]["amount"] == "0.05"
    api(gw_path, dict(gw, plan=dict(gw_plan, costAfter=True)), 204, "PUT")
    assert api("quote", quote)["cost"]["amount"] == "0.09"
    with (socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as customer,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as carrier, udp() as rtp):
        customer.bind(("127.0.0.6", 5070))
        carrier.bind(("127.0.0.4", 5082))
        customer.settimeout(2)
        carrier.settimeout(2)
        uri = "sip:991001@127.0.0.1"
        via = "Via: SIP/2.0/UDP 127.0.0.6:5070;branch=z9hG4bK" + uuid4().hex
        from_uri = "sip:88001@pbx.test:5070;user=phone"
        to_uri = "sip:991001@127.0.0.1:5060;transport=udp"
        headers = [via, f"From: <{from_uri}>;tag=customer", f"To: <{to_uri}>",
                   "Call-ID: number-rewrite", "Max-Forwards: 70"]
        send(customer, [f"INVITE {uri} SIP/2.0"] + headers +
             ["CSeq: 1 INVITE", "Contact: <sip:88001@127.0.0.6:5070>"], sdp(rtp.getsockname()[1]))
        forwarded = receive_gateway(carrier, "INVITE sip:008613800000001@127.0.0.4:5082")
        assert from_uri.replace("88001@", "02188880001@") in forwarded, forwarded
        assert to_uri.replace("991001@", "008613800000001@") in forwarded, forwarded
        respond(carrier, forwarded, "486 Busy Here")
        receive_gateway(carrier, "ACK ")
        final = receive(customer, "SIP/2.0 486")
        assert from_uri in final and to_uri in final, final
        headers[2] = re.search(r"^To: .*", final, re.M)[0].rstrip()
        send(customer, [f"ACK {uri} SIP/2.0"] + headers + ["CSeq: 1 ACK"])
    cdr = api("calls?direction=outbound")["rows"][0]
    assert cdr["carrier"] == gw["code"], cdr
    analysis = api("calls/" + cdr["id"] + "/analysis")
    steps = [step["stage"] for step in analysis["flow"]["steps"]]
    assert steps.index("主叫映射") < steps.index("呼出选路") < steps.index("被叫映射") < steps.index("成本费率"), steps
    assert analysis["relayedAt"] and not analysis["record"].get("rejected"), analysis
    assert [cdr[k] for k in ("caller", "called", "routeCaller", "routeCalled", "sentCaller", "sentCalled")] == [
        caller, "991001", "81001", "1001", "02188880001", "008613800000001"], cdr
    # 另一个账户的中继没有自己的路由。仅显式授权的映射可以使用话机账户。
    other = next(a["id"] for a in snapshot["accounts"] if a["id"] != account_id)
    api("trunks", dict(pbx, code="PBX2", accountId=other, sourceIp="127.0.0.7", maxCalls=0,
                       gatewayIp="127.0.0.7", plan=pbx_plan), 201)
    second = api("access")["trunks"][0]
    shared = dict(preview, accountId=other, customerId=second["id"])
    api("preview", shared, 404)
    api(path, dict(mapping, customerId=second["id"]), 204, "PUT")
    api("preview", preview, 404)
    assert api("preview", shared)["account"] == "A01"
    api("preview", dict(shared, caller="1001"), 404)
    api("accounts/" + other, dict(enabled=False), 204, "PATCH")
    assert "客户中继所属账户" in api("preview", shared, 404)["error"]
    api("accounts/" + other, dict(enabled=True), 204, "PATCH")
    api(gw_path, dict(gw, maxCalls=0, plan=dict(gw_plan, costAfter=True)), 204, "PUT")
    with (socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as customer,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as carrier, udp() as rtp, udp() as answer_rtp):
        customer.bind(("127.0.0.7", 5070))
        carrier.bind(("127.0.0.4", 5082))
        customer.settimeout(2)
        carrier.settimeout(2)
        call = "mapped-account"
        via = "Via: SIP/2.0/UDP 127.0.0.7:5070;branch=z9hG4bK"
        origin = "From: <sip:88001@pbx.test>;tag=customer"
        headers = [origin, f"Call-ID: {call}", "Max-Forwards: 70"]
        send(customer, [f"INVITE {uri} SIP/2.0", via + uuid4().hex, f"To: <{uri}>",
                        "CSeq: 1 INVITE", "Contact: <sip:88001@127.0.0.7:5070>"] + headers, sdp(rtp.getsockname()[1]))
        forwarded = receive_gateway(carrier, "INVITE sip:008613800000001@127.0.0.4:5082")
        contact = "sip:008613800000001@127.0.0.4:5082"
        reply = ["SIP/2.0 200 OK", f"Contact: <{contact}>"]
        for line in forwarded.splitlines():
            if line.startswith(("Via:", "Record-Route:", "From:", "To:", "Call-ID:", "CSeq:")):
                reply.append(line + (";tag=carrier" if line.startswith("To:") else ""))
        send(carrier, reply, sdp(answer_rtp.getsockname()[1]))
        answer = receive(customer, "SIP/2.0 200")
        assert "sip:88001@pbx.test" in answer and uri in answer, answer
        route = re.search(r"^Record-Route: (.+)\r$", answer, re.M)[1]
        for seq, method in enumerate(("ACK", "BYE"), 1):
            send(customer, [f"{method} {contact} SIP/2.0", via + uuid4().hex, f"To: <{uri}>;tag=carrier",
                            f"CSeq: {seq} {method}", "Route: " + route] + headers)
            message = receive_gateway(carrier, f"{method} {contact} SIP/2.0")
            assert "sip:02188880001@pbx.test" in message and "sip:008613800000001@127.0.0.1" in message, message
            if method == "ACK":
                # 两条中继均不限，只有映射话机限一路。第二通应在分配媒体前被拒绝。
                branch = via + uuid4().hex
                second_headers = [branch, origin, "Call-ID: mapped-busy", "Max-Forwards: 70"]
                send(customer, [f"INVITE {uri} SIP/2.0", f"To: <{uri}>", "CSeq: 1 INVITE",
                                "Contact: <sip:88001@127.0.0.7:5070>"] + second_headers, sdp(rtp.getsockname()[1]))
                busy = receive(customer, "SIP/2.0 480")
                assert_over_limit(busy)
                to = re.search(r"^To: .*", busy, re.M)[0].rstrip()
                send(customer, [f"ACK {uri} SIP/2.0", to, "CSeq: 1 ACK"] + second_headers)
                assert len(ng("list")["calls"]) == 1
        respond(carrier, message)
        receive(customer, "SIP/2.0 200")

    def settled():
        rows = {r["callId"]: r for r in api("calls?direction=outbound")["rows"]}
        row = rows[call]
        if not row.get("debit"):
            raise TimeoutError(row)
        assert row["accountId"] == account_id and row["callId"] == call, row
        assert row["debit"]["amount"] == "0.012" and row["charges"]["cost"] == "0.09", row
        assert not rows["mapped-busy"].get("debit")
    wait_ready(settled)
    api(gw_path, dict(gw, plan=dict(gw_plan, costAfter=True)), 204, "PUT")
    report = download_export(dict(carrierAccount=gw["carrierAccountId"]), "csv")
    billed = next(r for r in csv.DictReader(report.decode("utf-8-sig").splitlines()) if r["Call-ID"] == call)
    assert billed["落地中继"] == gw["code"], billed
    assert [billed[k] for k in ("主叫", "原始被叫", "送出主叫", "送出被叫")] == [
        caller, "991001", "02188880001", "008613800000001"], billed
    # 停用后应可改号，旧映射不能直接重新启用。重新编辑后绑定到当前话机。
    renamed = dict(phone, username="1003", password=PASSWORD)
    api(phone_path, renamed, 400, "PUT")
    api(path, dict(enabled=False), 204, "PATCH")
    api(phone_path, renamed, 204, "PUT")
    api(path, dict(enabled=True), 409, "PATCH")
    api(phone_path, dict(phone, password=PASSWORD), 204, "PUT")
    api(path, dict(mapping, customerId=second["id"]), 204, "PUT")
    assert api("preview", shared)["account"] == "A01"
    # 普通更新省略 plan 保留原设置。转户时不继承，且旧映射必须重新核对。
    second_path = "trunks/" + second["id"]
    config = {k: v for k, v in second.items() if k != "plan"}
    api(second_path, config, 204, "PUT")
    assert api("preview", shared)["account"] == "A01"
    transferred = dict(config, accountId=account_id)
    api(second_path, transferred, 400, "PUT")
    api(path, dict(enabled=False), 204, "PATCH")
    api(second_path, transferred, 204, "PUT")
    changed = api("access")
    assert changed["mappings"][0]["needsReview"]
    assert not next(t for t in changed["trunks"] if t["id"] == second["id"]).get("plan")
    api("preview", dict(shared, accountId=account_id), 400)
    api(path, dict(enabled=True), 409, "PATCH")
    api(second_path, second, 204, "PUT")
    api(path, dict(mapping, customerId=second["id"]), 204, "PUT")
    assert api("preview", shared)["account"] == "A01"
    api(gw_path, dict(gw, code=original_code, plan=dict(gw_plan, costAfter=True)), 204, "PUT")
    print("双向号码变换、跨账户计费、规整前后成本、SIP 应答恢复及 ACK/BYE 通过")


def check_outbound_call(phone, account_id, extension_id):
    with (socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as carrier, udp() as caller_rtp, udp() as callee_rtp):
        carrier.bind(("127.0.0.4", 5082))
        carrier.settimeout(2)
        offer = sdp(caller_rtp.getsockname()[1])
        source, port = phone.getsockname()
        phone_uri = "sip:1001@sip.test"
        upstream = "<sip:127.0.0.1;lr>"
        carrier_contact = "sip:010123@127.0.0.4:5082"

        def invite(call, called, expected, password=PASSWORD, from_user="1001"):
            uri = "sip:" + called + "@127.0.0.1"
            headers = [f"From: <sip:{from_user}@sip.test>;tag=phone", f"To: <{uri}>",
                       f"Call-ID: {call}", "Max-Forwards: 70", f"Route: {upstream}",
                       "Contact: <sip:1001@198.18.0.1:55429;ob>"]

            def tx(method, cseq, via, extra, body="", other_headers=None):
                send(phone, [f"{method} {uri} SIP/2.0", via, f"CSeq: {cseq} {method}"] +
                     (headers if other_headers is None else other_headers) + extra, body)

            via = f"Via: SIP/2.0/UDP {source}:{port};branch=z9hG4bK"
            first_via = via + uuid4().hex
            tx("INVITE", 1, first_via, [], offer)
            if expected == "silent":
                assert not select.select([phone], [], [], 0.3)[0], "未注册号码收到 SIP 应答"
                return
            denied = receive(phone, "SIP/2.0 407")
            ack_headers = [line for line in headers if not line.startswith(("Contact:", "To:"))]
            ack_headers.append(re.search(r"^To: .*", denied, re.M)[0].rstrip())
            tx("ACK", 1, first_via, [], other_headers=ack_headers)
            challenge = next(line for line in denied.splitlines() if line.lower().startswith("proxy-authenticate:"))
            assert 'realm="sip.test"' in challenge
            auth = digest_header("Proxy-Authorization", "INVITE", uri, "sip.test", password, "MD5", challenge)
            second_via = via + uuid4().hex
            tx("INVITE", 2, second_via, [auth], offer)
            if expected:
                final = receive(phone, "SIP/2.0 " + str(expected))
                if expected == "480 over limit":
                    assert_over_limit(final)
                ack_headers = [line for line in headers if not line.startswith(("Contact:", "To:"))]
                ack_headers.append(re.search(r"^To: .*", final, re.M)[0].rstrip())
                tx("ACK", 2, second_via, [], other_headers=ack_headers)

        invite("invalid-password", "010123", 407, password=NEW_PASSWORD)
        invite("different-caller", "010123", "silent", from_user="1002")
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as blocked:
            blocked.bind(("127.0.0.6", 5070))
            for _ in range(2):
                request(blocked, "INVITE", 1, uri="sip:010123@127.0.0.1", call="blocked-fixed", branch="blocked")
            assert not select.select([blocked], [], [], 0.3)[0], "未开放呼出的固定中继收到 SIP 应答"
        invite("invalid-destination", "invalid", 484)
        invite("no-outbound-route", "9191", 404)
        groups = {g["name"]: g["id"] for g in api("access")["rateGroups"]}
        api("rate-bindings/" + account_id, dict(target="account", clear=True), 204, "PUT")
        invite("missing-sale", "010123", 403)
        api("rate-bindings/" + account_id, dict(target="account", groupId=groups["账户价"]), 204, "PUT")
        api("rateGroups/" + groups["落地价"], dict(enabled=False), 204, "PATCH")
        invite("disabled-cost", "010123", 403)
        api("rateGroups/" + groups["落地价"], dict(enabled=True), 204, "PATCH")
        missed = api("calls?includeRejected=1&outcome=cost_rate&page=1&size=10&summary=1")
        assert missed["pagination"]["total"] == missed["totals"]["count"] == 1 and missed["totals"]["rated"] == 0, missed
        assert all(float(missed["totals"][field]) == 0 for field in ("sale", "cost", "profit")), missed
        analysis = api("calls/" + missed["rows"][0]["id"] + "/analysis")
        assert "成本费率组不可用" in analysis["flow"]["problem"] and analysis["relayedAt"] is None, analysis
        assert "销售费率" in [step["stage"] for step in analysis["flow"]["steps"]], analysis
        api("extensions/" + extension_id, dict(enabled=False), 204, "PATCH")
        invite("disabled-phone", "010123", 404)
        api("extensions/" + extension_id, dict(enabled=True), 204, "PATCH")
        api("accounts/" + account_id, dict(enabled=False), 204, "PATCH")
        invite("disabled-account-outbound", "010123", 404)
        api("accounts/" + account_id, dict(enabled=True), 204, "PATCH")
        original = next(a for a in api("access")["carrierAccounts"] if a["name"] == "上家甲")
        path = "carrierAccounts/" + original["id"]
        profile = dict(name=original["name"], number=original["number"], rateGroupId=original["rateGroupId"],
                       billingMode="prepaid", checkBalance=True, alertThreshold="0.000001")
        api(path, dict(profile, balance="10"), 400, "PUT")
        api(path, profile, 204, "PUT")
        def current():
            return next(a for a in api("access")["carrierAccounts"] if a["id"] == original["id"])

        api(path, dict(profile, alertThreshold=None), 204, "PUT")
        assert current()["alertThreshold"] is None and current()["checkBalance"]
        assert api("dashboard/alerts")["carriers"] == []
        api(path, profile, 204, "PUT")
        api(path, dict(name=original["name"], number=original["number"], rateGroupId=original["rateGroupId"],
                       checkBalance=False), 204, "PUT")
        assert current()["alertThreshold"] == "0.000001" and not current()["checkBalance"]
        assert api("dashboard/alerts")["carriers"] == [dict(
            name=original["name"], code=original["number"], balance="0", threshold="0.000001", total=1)]
        api(path, profile, 204, "PUT")
        api(path, dict(enabled=False), 204, "PATCH")
        assert api("dashboard/alerts")["carriers"] == []
        invite("disabled-carrier-account", "010123", 404)
        api(path, dict(enabled=True), 204, "PATCH")
        api(path + "/credit-limit", dict(creditLimit="0.049999"), 204, "PUT")
        invite("carrier-one-micro-short", "010123", 402)
        denied = api("calls?includeRejected=1&direction=outbound&outcome=rejected")["rows"]
        reasons = {r["callId"]: r["failureReason"] for r in denied}
        assert reasons == {"blocked-fixed": "outbound_off", "invalid-destination": "invalid_number",
                           "missing-sale": "sale_group", "disabled-cost": "cost_rate",
                           "no-outbound-route": "out_route", "disabled-phone": "phone_off",
                           "disabled-account-outbound": "account_off", "disabled-carrier-account": "carrier_off",
                           "carrier-one-micro-short": "cost_credit"}, reasons
        assert len(denied) == len(reasons) and all(not r.get("debit") and not r.get("charges") for r in denied)
        assert api(f"calls?includeRejected=1&accountId={account_id}&direction=outbound")["rows"] == []
        report_call(denied[0]["id"], "200", denied[0]["callId"])
        assert api("calls/" + denied[0]["id"] + "/analysis")["record"]["answeredAt"] is None
        credit = dict(carrierAccountId=original["id"], carrierName=original["name"], carrierNumber=original["number"],
                      amount="0.000001", reference="CARRIER-01")
        api("recharges", dict(credit, accountId=account_id), 400)
        api("recharges", dict(credit, reference="ORDER-0001"), 409)
        with ThreadPoolExecutor(max_workers=4) as pool:
            receipts = list(pool.map(lambda _: api("recharges", credit), range(4)))
        assert sum(r["replayed"] for r in receipts) == 3
        entry = receipts[0]["entry"]
        assert entry["carrierName"] == "上家甲" and entry["balanceAfter"] == "0.000001" and "accountId" not in entry
        assert api("dashboard/alerts")["carriers"] == []  # 正好等于阈值
        history = api("recharges?carrierAccountId=" + original["id"])["rows"]
        assert history == [entry] and all(r["entry"] == entry for r in receipts), (history, receipts)
        api("recharges", dict(credit, amount="10"), 409)
        assert api("calls?direction=outbound")["rows"] == []

        invite("outbound-phone", "010123", None)
        forwarded = receive_gateway(carrier, "INVITE sip:010123@127.0.0.4:5082;transport=udp SIP/2.0")
        assert "Call-ID: outbound-phone" in forwarded
        assert "Proxy-Authorization:" not in forwarded and "Route: " + upstream not in forwarded
        assert f"Contact: <sip:1001@{source}:{port}" in forwarded, forwarded
        rate = next(r for r in api("access")["rates"] if r["calledPrefix"] == "010" and r["callerPrefix"] == "10")
        api("rates/" + rate["id"], dict(rate, firstPrice="0.01"), 204, "PUT")
        pending = api("calls?direction=outbound")["rows"][0]
        assert not pending.get("charges") and not pending.get("pricingIssue"), pending
        route = re.search(r"^Record-Route: (.+)\r$", forwarded, re.M)[1]
        access = api("access")
        accounts = {a["name"]: a for a in access["carrierAccounts"]}
        original, replacement = accounts["上家甲"], accounts["上家乙"]
        gateway = next(t for t in access["trunks"] if t["code"] == "GW1-EDIT")
        for device in ["extensions/" + extension_id, "trunks/" + gateway["id"]]:
            check = api(device + "/delete-check")
            assert any("1 路" in b["message"] for b in check["blockers"]), check
            api(device, status=409, method="DELETE")
        api(f"trunks/{gateway['id']}/carrier-account", dict(carrierAccountId=replacement["id"]), 204, "PUT")
        api(path, dict(name="上家甲改名", number="00789", rateGroupId=original["rateGroupId"]), 204, "PUT")
        api(path, dict(enabled=False), 204, "PATCH")
        reply = ["SIP/2.0 200 OK"]
        for line in forwarded.splitlines():
            if line.startswith(("Via:", "Record-Route:", "From:", "To:", "Call-ID:", "CSeq:")):
                reply.append(line + (";tag=carrier" if line.startswith("To:") else ""))
        reply.append(f"Contact: <{carrier_contact}>")
        send(carrier, reply, sdp(callee_rtp.getsockname()[1]), destination=("127.0.0.1", 5060))
        answer = receive(phone, "SIP/2.0 200")
        send(phone, [f"ACK {carrier_contact} SIP/2.0",
                     f"Via: SIP/2.0/UDP {source}:{port};branch=z9hG4bK{uuid4().hex}",
                     f"From: <{phone_uri}>;tag=phone", next(line for line in reply if line.startswith("To: ")),
                     "Call-ID: outbound-phone", "CSeq: 2 ACK", "Max-Forwards: 70", f"Route: {route}"])
        receive_gateway(carrier, f"ACK {carrier_contact} SIP/2.0")
        to_caller, to_callee = relay_port(forwarded), relay_port(answer)
        media(caller_rtp, callee_rtp, to_callee, to_caller, 1)
        media(callee_rtp, caller_rtp, to_caller, to_callee, 1)

        caller_contact = re.search(r"^Contact: <([^>]+)>", forwarded, re.M)[1]
        send(carrier, [f"BYE {caller_contact} SIP/2.0",
                       f"Via: SIP/2.0/UDP 127.0.0.4:5082;branch=z9hG4bK{uuid4().hex}",
                       "From: " + next(line[4:] for line in reply if line.startswith("To: ")),
                       f"To: <{phone_uri}>;tag=phone", "Call-ID: outbound-phone",
                       "CSeq: 1 BYE", "Max-Forwards: 70", f"Route: {route}"])
        bye = receive(phone, f"BYE {caller_contact} SIP/2.0")
        respond(phone, bye)
        receive_gateway(carrier, "SIP/2.0 200")
        assert not ng("list")["calls"]

        def final_record():
            rows = api("calls?direction=outbound")["rows"]
            if not rows or not rows[0]["endedAt"] or not rows[0]["answeredAt"]:
                raise TimeoutError(rows)
            assert len(rows) == 1 and rows[0]["endedBy"] == "callee" and rows[0]["sipCode"] == 200, rows
            assert rows[0]["called"] == "010123" and rows[0]["carrier"] == "GW1-EDIT", rows
            assert rows[0]["charges"] == dict(sale="3", cost="0.05", profit="2.95", saleSeconds=6, costSeconds=60), rows
            assert rows[0]["debit"]["amount"] == "3", rows
            assert rows[0]["debit"]["balanceBefore"] == "12.040001" and rows[0]["debit"]["balanceAfter"] == "9.040001", rows
            debit = rows[0]["carrierDebit"]
            assert debit["accountId"] == original["id"] and debit["amount"] == "0.05", debit
            assert debit["balanceBefore"] == "0.000001" and debit["balanceAfter"] == "-0.049999", debit
            return rows[0]

        settled = wait_ready(final_record)
        assert api("calls?includeRejected=1&direction=outbound&outcome=answered")["rows"] == [settled]
        with ThreadPoolExecutor(max_workers=4) as pool:
            list(pool.map(lambda event: report_call(settled["id"], event, "outbound-phone"), ["200", "callee"] * 4))
        assert api("calls?direction=outbound")["rows"] == [settled]
        saved = current()
        assert saved["balance"] == "-0.049999" and saved["checkBalance"] and not saved["enabled"], saved
        assert api("recharges", credit)["entry"] == entry
        api("recharges", dict(credit, reference="STALE-CARRIER"), 400)
        api(path, dict(enabled=True), 204, "PATCH")

        check_credit_limit(account_id, rate, invite)
        check_carrier_report(settled, original, replacement)
        check_call_limits(phone, invite, offer)


def assert_over_limit(reply):
    assert reply.splitlines()[0] == "SIP/2.0 480 over limit", reply
    assert 'Reason: SIP;cause=480;text="over limit"' in reply.splitlines(), reply


def check_call_limits(phone, outbound, offer):
    gateway = next(t for t in api("access")["trunks"] if t["code"] == "GW1-EDIT")
    path = "trunks/" + gateway["id"]
    phone_uri = "sip:010123@127.0.0.1"
    pbx_uri = "sip:010124@127.0.0.1"
    branches = {}
    with (socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as carrier,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as pbx):
        carrier.bind(("127.0.0.3", 5075))
        carrier.settimeout(2)
        pbx.bind(("127.0.0.6", 5090))
        pbx.settimeout(2)

        def inbound(call, uri=phone_uri, body=offer):
            branches[call] = uuid4().hex
            request(carrier, "INVITE", 1, uri, call=call, branch=branches[call], body=body)

        def final(uri, status="480 over limit"):
            reply = receive(carrier, "SIP/2.0 " + status)
            if status == "480 over limit":
                assert_over_limit(reply)
            call = re.search(r"^Call-ID: (\S+)", reply, re.M)[1]
            request(carrier, "ACK", 1, uri, call=call, branch=branches.pop(call), tagged=True)

        def busy(target, invite, uri):
            respond(target, invite, "486 Busy Here")
            receive(target, "ACK ")
            final(uri, "486")

        # 四个工作进程竞争客户中继的最后一路，运营商不限。
        for i in range(4):
            inbound(f"limit-pbx-{i}", pbx_uri)
        pbx_invite = receive(pbx, "INVITE sip:010124@")
        for _ in range(3):
            final(pbx_uri)
        assert len(branches) == 1 and len(ng("list")["calls"]) == 1
        respond(pbx, pbx_invite, "180 Ringing")
        receive(carrier, "SIP/2.0 180")
        # 原事务的 INVITE 重传只重发振铃响应。
        call, branch = next(iter(branches.items()))
        request(carrier, "INVITE", 1, pbx_uri, call=call, branch=branch, body=offer)
        receive(carrier, "SIP/2.0 180")

        # 从不限调到一路，进行中的呼入应同时阻止同一运营商的新呼入和新呼出。
        api(path, dict(gateway, maxCalls=1), 204, "PUT")
        inbound("limit-carrier-in")
        final(phone_uri)
        outbound("limit-carrier-out", "010123", "480 over limit")
        api(path, dict(gateway, maxCalls=0), 204, "PUT")

        # 放开运营商后两类目标可同时振铃，话机仍独立限一路。
        inbound("limit-ringing")
        ringing = receive(phone, "INVITE sip:1001@")
        respond(phone, ringing, "180 Ringing")
        receive(carrier, "SIP/2.0 180")
        inbound("limit-phone-in")
        final(phone_uri)
        outbound("limit-phone-out", "010123", "480 over limit")
        assert len(ng("list")["calls"]) == 2
        live = api("calls/live")
        assert live["early"] == 2 and {c["callId"] for c in live["calls"]} == set(branches), live
        busy(phone, ringing, phone_uri)
        busy(pbx, pbx_invite, pbx_uri)

        # 本地拒绝和下游拒接都必须立即释放两端名额。
        api(path, dict(gateway, maxCalls=1), 204, "PUT")
        inbound("limit-no-sdp", body="")
        final(phone_uri, "488")
        inbound("limit-retry")
        busy(phone, receive(phone, "INVITE sip:1001@"), phone_uri)
        assert not branches and not ng("list")["calls"]

    def rejected():
        rows = [r for r in api("calls?direction=outbound")["rows"] if r["callId"].startswith("limit-")]
        if len(rows) != 2 or any(not r["endedAt"] for r in rows):
            raise TimeoutError(rows)
        assert all(r["sipCode"] == 480 and r["failureReason"] == "over_limit" and not r["answeredAt"] and r["charges"]["sale"] == "0"
                   and not r.get("debit") for r in rows), rows
    wait_ready(rejected)


def check_carrier_report(cdr, original, replacement):
    assert cdr["carrierAccountId"] == original["id"], cdr
    assert cdr["trunkIp"] == "127.0.0.4", cdr
    assert cdr["carrierAccountName"] == "上家甲" and cdr["carrierAccountNumber"] == "00123", cdr
    assert cdr["sentCalled"] == "010123", cdr
    start = datetime.fromisoformat(cdr["createdAt"]).astimezone(timezone(timedelta(hours=8)))
    params = dict(carrierAccount=original["id"], summary="1", month=start.strftime("%Y-%m"))
    report = api("calls?" + urlencode(params))
    assert report["rows"] == [cdr], report
    assert report["totals"] == dict(count=1, rated=1, sale="3.000000", cost="0.050000", profit="2.950000"), report
    page = api("calls?" + urlencode(dict(params, before=cdr["id"])))
    assert page["rows"] == [] and page["totals"] == report["totals"], page
    api("calls?" + urlencode(dict(params, until=start.isoformat())), status=400)
    replacement_rows = api("calls?" + urlencode(dict(params, carrierAccount=replacement["id"])))["rows"]
    assert len(replacement_rows) == 3 and all(r["carrierAccountName"] == "上家乙" for r in replacement_rows), replacement_rows

    filtered = dict(params, caller="*001*", called="010*", minSeconds=0, trunkIp="::ffff:127.0.0.4")
    assert api("calls?" + urlencode(filtered))["rows"] == [cdr]
    api("calls?trunkIp=127.0.0.4:5060", status=400)
    api("calls?minSeconds=-1", status=400)
    carrier_csv = download_export(filtered, "csv")
    rows = list(csv.DictReader(carrier_csv.decode("utf-8-sig").splitlines()))
    assert len(rows) == 1 and rows[0]["运营商结算账号"] == "00123" and rows[0]["Call-ID"] == "outbound-phone", rows
    assert rows[0]["运营商核算成本（元）"] == "0.05" and "客户应收（元）" not in rows[0], rows
    same_second = start.replace(tzinfo=None).isoformat(timespec="seconds")
    timed = dict(carrierAccount=original["id"], startTime=same_second, endTime=same_second)
    assert download_export(timed, "csv") == carrier_csv
    customer = dict(accountId=cdr["accountId"], month=params["month"], direction="outbound")
    report = api("calls?" + urlencode(dict(customer, summary="1")))
    assert len(report["rows"]) == 4 and "cost" not in report["totals"], report
    assert all(not set(r).intersection({"trunkIp", "routeCaller", "routeCalled", "sentCaller", "sentCalled", "carrierDebit"})
               for r in report["rows"]), report
    raw = download_export(customer, "csv")
    rows = list(csv.DictReader(raw.decode("utf-8-sig").splitlines()))
    assert len(rows) == 4 and any(r["客户应收（元）"] == "3" for r in rows), rows
    assert all(s not in raw.decode("utf-8-sig") for s in ["核算成本", "毛利", "落地中继", "上家甲", "上家乙", "00123", "送出主叫"])
    assert download_export(customer, "pdf").startswith(b"%PDF-")
    assert download_export(params, "pdf", startDate=start.date().isoformat(), endDate=start.date().isoformat()).startswith(b"%PDF-")


def download_export(filters, format, **dates):
    job = api("calls/exports?" + urlencode(filters), dict(format=format, **dates), 202)
    assert job["state"] == "queued", job

    def ready():
        item = next(r for r in api("calls/exports") if r["id"] == job["id"])
        assert item["state"] != "failed", item
        if item["state"] != "ready":
            raise TimeoutError(item)
        return item

    job = wait_ready(ready)
    path = f"/api/calls/exports/{job['id']}/download"
    with closing(http.client.HTTPConnection("127.0.0.1", 8080, timeout=4)) as conn:
        conn.request("GET", path, headers={"Cookie": cookie, "Range": "bytes=0-3"})
        response = conn.getresponse()
        assert response.status == 206 and len(response.read()) == 4
        conn.request("GET", path, headers={"Cookie": cookie})
        response = conn.getresponse()
        assert response.status == 200 and "attachment" in response.getheader("Content-Disposition")
        return response.read()


def report_call(record_id, event, call_id):
    conn = http.client.HTTPConnection("127.0.0.1", 8080, timeout=4)
    try:
        conn.request("POST", f"/internal/trunks/calls/{record_id}/{event}", call_id)
        response = conn.getresponse()
        assert response.status == 204, (event, response.status)
    finally:
        conn.close()


def check_credit_limit(account_id, rate, invite):
    account_path = f"accounts/{account_id}/credit-limit"
    rate_path = "rates/" + rate["id"]
    api(account_path, {"creditLimit": "-1"}, 400, "PUT")
    api(account_path, {"creditLimit": "2"}, 204, "PUT")

    def start(call_id):
        conn = http.client.HTTPConnection("127.0.0.1", 8080, timeout=4)
        try:
            conn.request("POST", "/internal/trunks/outbound/phone/sip.test/1001/010123", call_id)
            response = conn.getresponse()
            assert response.status == 200, (call_id, response.status)
            return response.read().decode().rsplit("|", 1)[1]
        finally:
            conn.close()

    def balance():
        account = next(a for a in api("access")["accounts"] if a["id"] == account_id)
        assert account["creditLimit"] == "2"
        return account["balance"]

    def finish(call_id, result, wait=0):
        record_id = start(call_id)
        if result == "caller":
            report_call(record_id, "200", call_id)
            if wait:
                time.sleep(wait)
        with ThreadPoolExecutor(max_workers=4) as pool:
            list(pool.map(lambda _: report_call(record_id, result, call_id), range(4)))
        return api("calls?direction=outbound")["rows"][0]

    # 首段使用部分授信，续段使已接通的通话超过额度。
    api(rate_path, dict(rate, firstSeconds=1, firstPrice="10", nextSeconds=60, nextPrice="1.5"), 204, "PUT")
    charged = finish("credit-limit-call", "caller", wait=1.05)
    assert charged["debit"]["amount"] == "11.5" and balance() == "-2.459999", charged
    assert api("dashboard/alerts")["customers"][0]["balance"] == "-2.459999"
    api(rate_path, dict(rate, firstPrice="0.54", nextPrice="1"), 204, "PUT")
    invite("over-credit-limit", "010123", 402)

    api(rate_path, dict(rate, firstPrice="0", nextPrice="0"), 204, "PUT")
    free = finish("free-call-on-credit", "caller")
    assert free["charges"]["sale"] == "0" and not free.get("debit") and balance() == "-2.459999", free
    assert free["carrierDebit"]["amount"] == "0.05" and free["carrierDebit"]["balanceAfter"] == "-0.1", free

    api("recharges", dict(accountId=account_id, amount="1", reference="RECOVER-CREDIT"), 200)
    api(rate_path, dict(rate, firstPrice="0.54", nextPrice="1"), 204, "PUT")
    failed = finish("call-after-recharge", "486")
    assert failed["charges"]["sale"] == "0" and not failed.get("debit") and balance() == "-1.459999", failed
    assert not failed.get("carrierDebit")


def register(sock, seq, status, expires=180, domain="sip.test", password=PASSWORD, algorithm=None, user="1001", contact=None):
    uri = "sip:127.0.0.1"
    address, port = sock.getsockname()
    aor = f"sip:{user}@{domain}"
    auth = ""
    for step in range(2):
        headers = [
            "REGISTER " + uri + " SIP/2.0",
            f"Via: SIP/2.0/UDP {address}:{port};branch=z9hG4bK" + uuid4().hex,
            f"From: <{aor}>;tag=phone", f"To: <{aor}>",
            f"Call-ID: lab-phone-{port}", f"CSeq: {seq + step} REGISTER", "Max-Forwards: 10",
        ]
        if expires is not None:
            peer = contact or f"{address}:{port}"
            headers.append(f"Contact: <sip:{user}@{peer}>;expires={expires}")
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
        auth = digest_header("Authorization", "REGISTER", uri, domain, password, algorithm, selected, user)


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


if __name__ == "__main__" and sys.argv[1:] == ["--monthly-minimum"]:
    with (service("openvos", "-config", "/tmp/openvos.toml"),
          media_service(),
          service("opensips", "-F", "-u", "opensips", "-f", "/tmp/openvos-sip/opensips.cfg"),
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as phone,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as carrier,
          socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as customer):
        wait_ready(lambda: api("access", status=401))
        phone.bind(("127.0.0.2", 5064))
        phone.settimeout(0.4)
        wait_ready(lambda: register(phone, 1, 403, domain="new.sip.test", password=NEW_PASSWORD))
        carrier.bind(("127.0.0.3", 5075))
        carrier.settimeout(2)
        uri = "sip:8010124@127.0.0.1"
        send(carrier, [f"INVITE {uri} SIP/2.0", f"Via: SIP/2.0/UDP 127.0.0.3:5075;branch=z9hG4bK{uuid4().hex}",
                       "From: <sip:88001@127.0.0.3:5075>;tag=carrier", f"To: <{uri}>", "Max-Forwards: 70",
                       "Call-ID: monthly-minimum-in", "CSeq: 1 INVITE", "Contact: <sip:88001@127.0.0.3:5075>"])
        receive(carrier, "SIP/2.0 404 No Inbound Route")
        customer.bind(("127.0.0.7", 5070))
        customer.settimeout(2)
        uri = "sip:991001@127.0.0.1"
        send(customer, [f"INVITE {uri} SIP/2.0", f"Via: SIP/2.0/UDP 127.0.0.7:5070;branch=z9hG4bK{uuid4().hex}",
                        "From: <sip:88001@127.0.0.7:5070>;tag=customer", f"To: <{uri}>", "Max-Forwards: 70",
                        "Call-ID: monthly-minimum-out", "CSeq: 1 INVITE", "Contact: <sip:88001@127.0.0.7:5070>"])
        receive(customer, "SIP/2.0 402 Insufficient Balance")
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
    before = next(a for a in api("access")["accounts"] if a["id"] == account_id)
    profile = dict(name=before["name"], billingMode=before["billingMode"], company="联调公司",
                   email="account@example.test", mobile="+8613800000000")
    api("accounts/" + account_id, profile, 204, "PUT")
    saved = next(a for a in api("access")["accounts"] if a["id"] == account_id)
    assert all(saved[key] == value for key, value in profile.items()), saved
    assert all(saved[key] == before[key] for key in ("balance", "rateGroupId", "creditLimit", "enabled", "code")), saved
    api("system/smtp/test", dict(to="test@example.test"), 400)
    smtp = dict(host="smtp.example.test", port=587, mode="starttls", username="test@example.test",
                password="local-only-secret", from_="test@example.test")
    smtp["from"] = smtp.pop("from_")
    api("system/smtp", smtp, 204, "PUT")
    assert api("system/notifications")["smtp"] == dict(host=smtp["host"], port=587, mode="starttls",
        username=smtp["username"], passwordSet=True, **{"from": smtp["from"]})
    api("system/wecom", dict(webhook="https://example.test/cgi-bin/webhook/send?key=local-test-only-0001", enabled=True), 400, "PUT")
    api("system/wecom", dict(webhook="https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=local-test-only-0001", enabled=True), 204, "PUT")
    assert api("system/notifications")["wecom"] == dict(configured=True, enabled=True)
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
        status = api("system/status")
        assert status == dict(opensips=True, rtpengine=True, database=True), status
        check_carrier_options(client)
        seq = 3
        for algorithm in algorithms[1:]:
            register(client, seq, 200, algorithm=algorithm)
            seq += 2
        check_inbound_calls(client, account_id, seq)
        check_outbound_call(client, account_id, extension_id)
        check_number_transforms(account_id, extension_id)
        check_removal(account_id)
        from dynamic_trunks import check_dynamic_trunks
        check_dynamic_trunks(api, account_id, register, digest_header, PASSWORD, NEW_PASSWORD)
        api("system/wecom", dict(enabled=False), 204, "PUT")
        seq += 4
        assert api("access")["extensions"][0]["online"]
        assert api("extensions/online") == [extension_id]
        assert api("dashboard/access")["registeredExtensions"] == 1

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
        assert api("dashboard/access")["registeredExtensions"] == 1
        register(second_client, 5, 200, 0)
        assert not api("access")["extensions"][0]["online"]
        assert api("extensions/online") == []
        assert api("dashboard/access")["registeredExtensions"] == 0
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
                       password=NEW_PASSWORD, enabled=True, maxCalls=3)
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
        assert "有效注册" in api(edit, status=409, method="DELETE")["error"]
print("OpenVOS 管理端与 Digest 注册验证通过")
