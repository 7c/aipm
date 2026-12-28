#!/usr/bin/env python3
"""A driver for the vault of AIPM: accounts on RabbitMQ, through its management plugin.

The vault starts this once for each question. The question comes as JSON on the input, the answer
goes as JSON to the output. `aipm vault driver guide` explains it.
"""
import base64
import json
import re
import ssl
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

ABOUT = {
    "protocol": 1,
    "kind": "rabbitmq",
    "title": "RabbitMQ",
    "address": "https://mq1.example.com:15671",
    "connects": "Over HTTPS to the management plugin. The certificate is checked.",
    "login": [
        {"name": "user", "title": "Admin user", "required": True, "help": "One with the tag administrator"},
        {"name": "password", "title": "Password", "secret": True, "required": True},
        {"name": "vhost", "title": "Virtual host", "help": "Without one it is /"},
        {"name": "certificate", "title": "Certificate of its authority", "long": True, "help": "In PEM, when the system does not know it"},
    ],
    # The choices go from the least to the most: the ceiling is one of them.
    "rights": [
        {"name": "level", "title": "What it may do", "required": True,
         "choices": [{"value": "read", "title": "Read messages"}, {"value": "write", "title": "Read and send messages"}]},
        {"name": "names", "title": "Queues and exchanges", "required": True, "patterns": True,
         "help": "Names with commas in between. A * at the end stands for everything that begins like this, such as shop.*"},
    ],
    "renews": True,
}


MOST = 32 << 20  # bytes of one answer


class Problem(Exception):
    """Something to tell the owner of the vault."""


class Server:
    def __init__(self, question):
        self.address, self.login = question["address"], question["login"]
        self.until = time.monotonic() + question["seconds"]
        trust = ssl.create_default_context(cadata=self.login.get("certificate") or None)
        # No redirect and no proxy: the login goes to this address and nowhere else.
        plain = type("Plain", (urllib.request.HTTPRedirectHandler,), {"redirect_request": lambda *_: None})
        self.opener = urllib.request.build_opener(plain, urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(context=trust))

    def call(self, method, *path, body=None, absent=False):
        """absent says that it is fine when the thing is not there."""
        address = self.address + "/api/" + "/".join(urllib.parse.quote(p, safe="") for p in path)
        request = urllib.request.Request(address, method=method, data=json.dumps(body).encode() if body is not None else None)
        basic = base64.b64encode((self.login["user"] + ":" + self.login["password"]).encode()).decode()
        request.add_header("Authorization", "Basic " + basic)
        request.add_header("Content-Type", "application/json")
        try:
            with self.opener.open(request, timeout=max(1, self.until - time.monotonic())) as answer:
                text = answer.read(MOST + 1)
                if len(text) > MOST:
                    raise Problem("RabbitMQ answered with more than anybody can read")
                return json.loads(text) if text else None
        except urllib.error.HTTPError as e:
            if e.code == 404 and absent:
                return None
            if e.code == 401:
                raise Problem("RabbitMQ does not take this login")
            raise Problem(f"RabbitMQ answered {e.code} to {method} /api/{path[0]}")
        except (OSError, ValueError) as e:
            raise Problem(f"RabbitMQ cannot be reached or understood: {getattr(e, 'reason', e)}")

    @property
    def vhost(self):
        return self.login.get("vhost") or "/"

    def connections(self, user=None):
        return [c for c in self.call("GET", "connections") if user in (None, c.get("user"))]


def tags(me):
    return me["tags"] if isinstance(me["tags"], list) else me["tags"].split(",")


def check(server, question):
    if "administrator" not in tags(server.call("GET", "whoami")):
        raise Problem("this user is no administrator there, so it cannot make accounts")
    server.call("GET", "vhosts", server.vhost)
    return {}


def create(server, question):
    account, rights = question["account"], question["rights"]
    names = "|".join(re.escape(n[:-1]) + ".*" if n.endswith("*") else re.escape(n) for n in rights["names"])
    these, nothing = f"^({names})$", "^$"
    server.call("PUT", "users", account, body={"password": question["password"], "tags": ""})
    server.call("PUT", "permissions", server.vhost, account,
                body={"configure": nothing, "write": these if rights["level"] == "write" else nothing, "read": these})
    # The user and the password are those of the question: the vault adds them by itself.
    return {"login": {"vhost": server.vhost}}


def end(server, question):
    account = question["account"]
    server.call("DELETE", "users", account, absent=True)
    # Nobody can sign in with it any more. Who still is gets cut off.
    while still := server.connections(account):
        for c in still:
            server.call("DELETE", "connections", c["name"], absent=True)
        if time.monotonic() > server.until - 2:
            raise Problem("the user is removed, but some of its connections are still open")
        time.sleep(1)
    return {}


def accounts(server, question):
    open_now = [c.get("user") for c in server.connections()]
    names = [u["name"] for u in server.call("GET", "users") if u["name"].startswith("aipm_")]
    return {"accounts": [{"name": n, "connections": open_now.count(n)} for n in names]}


def renew(server, question):
    me = server.call("GET", "whoami")
    server.call("PUT", "users", me["name"], body={"password": question["password"], "tags": ",".join(tags(me))})
    return {}


def main():
    question = json.load(sys.stdin)
    if question["do"] == "describe":
        return ABOUT
    does = {"check": check, "create": create, "end": end, "list": accounts, "renew": renew}[question["do"]]
    return does(Server(question), question)


try:
    answer = main()
except Problem as e:
    answer = {"problem": str(e)}
json.dump(answer, sys.stdout)
