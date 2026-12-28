"""What an account from the example driver can do at a real RabbitMQ: called by test-rabbitmq.sh.

It speaks just enough AMQP 0-9-1 to sign in and to declare or read a queue.
"""
import base64
import json
import socket
import struct
import subprocess
import sys
import time
import urllib.error
import urllib.request

driver, address, broker = sys.argv[1:]
admin = {"user": "admin", "password": sys.stdin.readline().strip()}


def ask(do, login=admin, **more):
    question = {"protocol": 1, "do": do, "seconds": 27, "address": address, "login": login, **more}
    return json.loads(subprocess.run([driver], input=json.dumps(question), capture_output=True, text=True, check=True).stdout)


def http(method, path, body=None):
    request = urllib.request.Request(address + "/api/" + path, method=method, data=json.dumps(body).encode() if body else None)
    request.add_header("Authorization", "Basic " + base64.b64encode(f"admin:{admin['password']}".encode()).decode())
    request.add_header("Content-Type", "application/json")
    with urllib.request.urlopen(request) as answer:
        return answer.read()


class Client:
    def __init__(self, user, password):
        host, port = broker.rsplit(":", 1)
        self.s = socket.create_connection((host, int(port)), timeout=10)
        self.s.sendall(b"AMQP\x00\x00\x09\x01")
        self.expect(10, 10)
        plain = b"\0" + user.encode() + b"\0" + password.encode()
        self.send(0, 10, 11, struct.pack(">I", 0) + b"\x05PLAIN" + struct.pack(">I", len(plain)) + plain + b"\x05en_US")
        self.expect(10, 30)
        self.send(0, 10, 31, struct.pack(">HIH", 10, 131072, 0))
        self.send(0, 10, 40, b"\x01/\0\0")
        self.expect(10, 41)
        self.send(1, 20, 10, b"\0")
        self.expect(20, 11)

    def send(self, channel, cls, method, args):
        body = struct.pack(">HH", cls, method) + args
        self.s.sendall(struct.pack(">BHI", 1, channel, len(body)) + body + b"\xce")

    def read(self):
        def exactly(n):
            got = b""
            while len(got) < n:
                more = self.s.recv(n - len(got))
                if not more:
                    raise EOFError
                got += more
            return got
        kind, _, size = struct.unpack(">BHI", exactly(7))
        body = exactly(size + 1)[:-1]
        return struct.unpack(">HH", body[:4]) if kind == 1 else (0, 0)

    def expect(self, *want):
        got = self.read()
        if got != want:
            raise PermissionError(f"{got} in place of {want}")

    def get(self, queue):
        self.send(1, 60, 70, struct.pack(">H", 0) + bytes([len(queue)]) + queue.encode() + b"\x01")
        self.expect(60, 72)  # there is nothing in it, and it may look


def may(what):
    try:
        what()
        return True
    except (PermissionError, EOFError, ConnectionError):
        return False


wrong = []
def check(what, ok):
    print("  " + ("✔" if ok else "✘") + " " + what)
    if not ok:
        wrong.append(what)


for queue in ("shop.orders", "bank"):
    http("PUT", f"queues/%2F/{queue}", {"durable": True})
assert ask("create", account="aipm_shop_1", password="Made-for-this-1", rights={"level": "read", "names": ["shop.*"]}, until="2030-01-01T00:00:00Z") == {"login": {"vhost": "/"}}
shop = Client("aipm_shop_1", "Made-for-this-1")
check("the account reads what it was given", may(lambda: shop.get("shop.orders")))
check("and nothing else", not may(lambda: Client("aipm_shop_1", "Made-for-this-1").get("bank")))
check("it makes no queues", not may(lambda: (c := Client("aipm_shop_1", "Made-for-this-1")).send(1, 50, 10, struct.pack(">H", 0) + b"\x06shop.x" + b"\0" + struct.pack(">I", 0)) or c.expect(50, 11)))
for _ in range(20):  # the management plugin counts every few seconds
    listed = [a for a in ask("list")["accounts"] if a["name"] == "aipm_shop_1"]
    if listed and listed[0]["connections"]:
        break
    time.sleep(1)
check("its connection is seen", bool(listed and listed[0]["connections"]))
check("it is ended", ask("end", account="aipm_shop_1", rights={}) == {})
check("its connection is cut", not may(lambda: shop.get("shop.orders")))
check("it cannot come back", not may(lambda: Client("aipm_shop_1", "Made-for-this-1")))
check("it is not listed any more", ask("list") == {"accounts": []})
check("the admin takes a new password", ask("renew", password="Another-one-1") == {})
check("the old one is refused", "problem" in ask("check"))
admin["password"] = "Another-one-1"
check("the new one works, still as an administrator", ask("check") == {})
sys.exit(1 if wrong else 0)
