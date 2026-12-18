"""隔离容器内的 SIP、MI 与双向媒体联调。"""
import json
import re
import shutil
import socket
import struct
import subprocess
import time
from contextlib import ExitStack, contextmanager
from pathlib import Path
from uuid import uuid4

IP = "127.0.0.1"
PROXY = (IP, 5060)
PHONE = "sip:1001@127.0.0.1"
CONTACT = PHONE + ":5064"
CALL = "openvos-lab"
SIP = "/build/opensips/opensips"
RTP = "/build/rtpengine/daemon/rtpengine"
CFG = Path("/tmp/opensips/opensips.cfg")


def check_config(valid=True):
    result = subprocess.run([SIP, "-C", "-f", CFG], capture_output=True, text=True)
    assert (result.returncode == 0) == valid, result.stderr
    print("opensips -C", result.returncode)


@contextmanager
def service(*args):
    log = Path("/tmp", Path(args[0]).name + ".log")
    with log.open("w") as output:
        proc = subprocess.Popen(args, stdout=output, stderr=output)
        try:
            yield
        except Exception:
            print(log.read_text()[-3500:])
            raise
        finally:
            proc.terminate()
            proc.wait(timeout=8)


def udp(port=0):
    sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    sock.bind((IP, port))
    sock.settimeout(3)
    return sock


def ng(command):
    with udp() as client:
        client.settimeout(0.5)
        cookie = uuid4().hex.encode()
        client.sendto(cookie + b" " + json.dumps({"command": command}).encode(), (IP, 2223))
        prefix, body = client.recv(8192).split(b" ", 1)
        assert prefix == cookie
        return json.loads(body)


def mi(method, error=None):
    with socket.socket(socket.AF_UNIX, socket.SOCK_DGRAM) as client:
        client.settimeout(4)
        path = "/tmp/" + uuid4().hex
        client.bind(path)
        data = json.dumps({"jsonrpc": "2.0", "method": method, "id": 1})
        client.sendto(data.encode(), "/tmp/openvos-mi.sock")
        response = json.loads(client.recv(65535))
    if error:
        assert response["error"]["code"] == error, response
        print(method, response["error"])
        return
    assert "result" in response, response
    return response["result"]


def wait_ready(probe):
    for _ in range(30):
        try:
            return probe()
        except (FileNotFoundError, ConnectionRefusedError, TimeoutError):
            time.sleep(0.1)
    raise TimeoutError(probe)


def sdp(port):
    return (f"v=0\r\no=- 1 1 IN IP4 {IP}\r\ns=OpenVOS\r\nc=IN IP4 {IP}\r\n"
            f"t=0 0\r\nm=audio {port} RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\n")


def send(sock, headers, body=""):
    if body:
        headers.append("Content-Type: application/sdp")
    headers.append(f"Content-Length: {len(body)}")
    sock.sendto(("\r\n".join(headers) + "\r\n\r\n" + body).encode(), PROXY)


def request(sock, method, seq, uri=PHONE, route="", body="", expires=300, call=CALL,
            branch=None, tagged=False):
    port = sock.getsockname()[1]
    caller = PHONE if method == "REGISTER" else f"sip:pbx@{IP}:{port}"
    headers = [
        f"{method} {uri} SIP/2.0",
        f"Via: SIP/2.0/UDP {IP}:{port};branch=z9hG4bK{branch or uuid4().hex}",
        f"From: <{caller}>;tag=caller",
        f"To: <{PHONE}>" + (";tag=phone" if route or tagged else ""),
        f"Call-ID: {call}", f"CSeq: {seq} {method}", "Max-Forwards: 10",
    ]
    if method == "REGISTER":
        headers.append(f"Contact: <{CONTACT}>;expires={expires}")
    elif method == "INVITE":
        headers.append(f"Contact: <{caller}>")
    if route:
        headers.append("Route: " + route)
    send(sock, headers, body)


def receive(sock, expected):
    while True:
        data = sock.recv(16384).decode()
        if not data.startswith("SIP/2.0 100 "):
            break
    print(data.splitlines()[0])
    assert data.startswith(expected), data
    return data


def respond(phone, inbound, status="200 OK", body=""):
    headers = ["SIP/2.0 " + status]
    for line in inbound.splitlines():
        if line.startswith(("Via:", "Record-Route:", "From:", "To:", "Call-ID:", "CSeq:")):
            if line.startswith("To:") and ";tag=" not in line:
                line += ";tag=phone"
            headers.append(line)
    headers.append(f"Contact: <{CONTACT}>")
    send(phone, headers, body)


def answer(phone, method, body=""):
    inbound = receive(phone, f"{method} {CONTACT} SIP/2.0")
    assert f"Call-ID: {CALL}\r\n" in inbound
    respond(phone, inbound, body=body)
    return inbound


def relay_port(message):
    port = int(re.search(r"\r\nm=audio (\d+) RTP/AVP", message)[1])
    assert 30000 <= port <= 30100, message
    assert f"c=IN IP4 {IP}\r\n" in message
    return port


def media(sender, receiver, target, source, seq):
    # PCMU 每帧 20 ms。校验来源和负载，防止端点直连造成假阳性。
    ssrc = sender.getsockname()[1]
    packet = struct.pack("!BBHII", 128, 0, seq, seq * 160, ssrc) + bytes([seq]) * 160
    sender.sendto(packet, (IP, target))
    data, peer = receiver.recvfrom(2048)
    assert peer == (IP, source) and data == packet, (peer, source)


def dialog():
    dialogs = mi("dialog:list")["Dialogs"]
    assert len(dialogs) == 1 and dialogs[0]["callid"] == CALL, dialogs
    assert dialogs[0]["state"] == 4, dialogs
    return dialogs[0]["ID"]


def options(pbx, status):
    request(pbx, "OPTIONS", 1, call=uuid4().hex)
    receive(pbx, "SIP/2.0 " + status)


def cancel_test(pbx, phone):
    # CANCEL 和非 2xx 的 ACK 复用 INVITE 的 Via 分支和 CSeq。
    branch = uuid4().hex
    request(pbx, "INVITE", 1, body=sdp(20000), call="cancel", branch=branch)
    invite = receive(phone, f"INVITE {CONTACT} SIP/2.0")
    respond(phone, invite, "180 Ringing")
    receive(pbx, "SIP/2.0 180")
    assert ng("list")["calls"] == ["cancel"]
    request(pbx, "CANCEL", 1, call="cancel", branch=branch)
    cancel = receive(phone, f"CANCEL {CONTACT} SIP/2.0")
    respond(phone, cancel)
    receive(pbx, "SIP/2.0 200")
    respond(phone, invite, "487 Request Terminated")
    receive(phone, f"ACK {CONTACT} SIP/2.0")
    receive(pbx, "SIP/2.0 487")
    request(pbx, "ACK", 1, call="cancel", branch=branch, tagged=True)
    assert ng("list")["calls"] == []
    print("CANCEL RTPengine calls []")


def reload_routes(pbx):
    original_id = dialog()
    path = CFG.parent / "routes/main.cfg"
    updated = path.read_text().replace("LabV1", "LabV2")
    path.write_text(updated)
    check_config()
    assert mi("core:reload_routes") == "OK"
    options(pbx, "200 LabV2")
    assert dialog() == original_id
    try:
        path.write_text("route {\n")
        check_config(valid=False)
        mi("core:reload_routes", error=500)
        options(pbx, "200 LabV2")
        assert dialog() == original_id
    finally:
        path.write_text(updated)
    check_config()
    print("dialog:list ID", original_id, "state 4")


def call_test(pbx, phone, a, b):
    with udp() as unknown:
        options(unknown, "403")
    options(pbx, "404")
    request(phone, "REGISTER", 1, "sip:127.0.0.1", call="registration")
    receive(phone, "SIP/2.0 200")
    options(pbx, "200 LabV1")
    request(pbx, "INVITE", 1, body=sdp(a.getsockname()[1]))
    offer = answer(phone, "INVITE", sdp(b.getsockname()[1]))
    reply = receive(pbx, "SIP/2.0 200")
    route = re.search(r"Record-Route: (.+?)\r\n", reply)[1]
    request(pbx, "ACK", 1, CONTACT, route)
    receive(phone, f"ACK {CONTACT} SIP/2.0")
    to_a, to_b = relay_port(offer), relay_port(reply)
    assert ng("list")["calls"] == [CALL]
    print("RTP", to_a, to_b)
    for seq in (1, 2):
        media(a, b, to_b, to_a, seq)
        media(b, a, to_a, to_b, seq)
        if seq == 1:
            reload_routes(pbx)
    request(pbx, "BYE", 2, CONTACT, route)
    answer(phone, "BYE")
    receive(pbx, "SIP/2.0 200")
    states = [d["state"] for d in mi("dialog:list")["Dialogs"]]
    assert states in ([], [5]), states
    assert ng("list")["calls"] == []
    print("BYE dialog states", states, "RTPengine calls []")
    cancel_test(pbx, phone)
    request(phone, "REGISTER", 2, "sip:127.0.0.1", expires=0, call="registration")
    receive(phone, "SIP/2.0 200")
    options(pbx, "404")


def main():
    if not __debug__:
        raise RuntimeError("测试需要启用 Python 断言")
    shutil.copytree("/cfg", CFG.parent)
    print("Debian", Path("/etc/debian_version").read_text().strip())
    for command, version in (([SIP, "-V"], "opensips 4.0.3"), ([RTP, "--version"], "mr26.3.1.7")):
        output = subprocess.check_output(command, stderr=subprocess.STDOUT, text=True)
        print(output.splitlines()[0])
        assert version in output
    check_config()
    with ExitStack() as stack:
        stack.enter_context(service(RTP, "--config-file=/media-config/rtpengine.conf"))
        assert wait_ready(lambda: ng("ping"))["result"] == "pong"
        stack.enter_context(service(SIP, "-F", "-w", CFG.parent, "-f", CFG))
        version = wait_ready(lambda: mi("core:version"))
        print("core:version", version)
        assert "4.0.3" in version["Server"]
        commands = mi("core:which")
        nodes = mi("rtpengine:show")
        print("core:which", len(commands), "rtpengine:show", nodes)
        assert nodes[0]["Nodes"][0]["disabled"] == 0
        assert {"core:reload_routes", "dialog:list", "rtpengine:show"} <= set(commands)
        call_test(*(stack.enter_context(udp(port)) for port in (5062, 5064, 20000, 20002)))
    print("OpenVOS SIP + RTP OK")


if __name__ == "__main__":
    main()
