// A database for the tests of the vault: it speaks as much of the protocol of Redis as the vault
// needs to make an account and to remove it, and it takes the login of such an account.
//
//   node e2e/redis.mjs <admin password>   says on which port it listens
//   node e2e/redis.mjs login              signs in with what `aipm vault run` gives it
import { createHash } from "node:crypto";
import { connect, createServer } from "node:net";

const hash = (text) => "#" + createHash("sha256").update(text).digest("hex");
const users = new Map([["default", { on: true, hash: hash(process.argv[2]) }]]);
const clients = new Map(); // the connection and who signed in with it

const text = (s) => `$${Buffer.byteLength(s)}\r\n${s}\r\n`;
const list = (all) => `*${all.length}\r\n${all.map(text).join("")}`;
const ok = "+OK\r\n";

function answer(socket, [name, ...rest]) {
  const what = [name, ...rest.slice(0, 1)].join(" ").toUpperCase();
  if (name.toUpperCase() === "HELLO") {
    const [user, password] = rest.slice(2);
    if (!users.get(user)?.on || users.get(user).hash !== hash(password)) return "-WRONGPASS invalid username-password pair or user is disabled.\r\n";
    clients.set(socket, user);
    return `*14\r\n${["server", "redis", "version", "7.4.1"].map(text).join("")}${text("proto")}:2\r\n${text("id")}:1\r\n${["mode", "standalone", "role", "master"].map(text).join("")}${text("modules")}*0\r\n`;
  }
  const me = clients.get(socket);
  if (!me) return "-NOAUTH Authentication required.\r\n";
  if (what === "PING") return "+PONG\r\n";
  if (me !== "default") return "-NOPERM this user has no permissions to run this command\r\n";
  switch (what) {
    case "ACL CAT":
      return rest.length > 1 ? list(["get", "set", "scan", "ping"]) : list(["all"]);
    case "ACL USERS":
      return list([...users.keys()]);
    case "ACL SETUSER":
      users.set(rest[1], { on: rest.includes("on"), hash: rest.find((r) => r.startsWith("#")) });
      return ok;
    case "ACL DELUSER":
      return users.delete(rest[1]) ? ":1\r\n" : ":0\r\n";
    case "CLIENT LIST":
      return text([...clients.values()].map((user, i) => `id=${i} user=${user}\n`).join(""));
    case "CLIENT KILL": {
      const those = [...clients].filter(([, user]) => user === rest[2]);
      for (const [other] of those) other.destroy();
      return `:${those.length}\r\n`;
    }
  }
  return "-ERR unknown command\r\n";
}

if (process.argv[2] === "login") {
  const { ACCESS_HOST, ACCESS_PORT, ACCESS_USER, ACCESS_PASSWORD } = process.env;
  const socket = connect(Number(ACCESS_PORT), ACCESS_HOST);
  socket.write(list(["HELLO", "2", "AUTH", ACCESS_USER, ACCESS_PASSWORD]) + list(["PING"]));
  let got = "";
  socket.on("data", (more) => {
    got += more;
    if (got.endsWith("+PONG\r\n")) console.log("the database lets it in");
    if (got.endsWith("+PONG\r\n") || got.startsWith("-")) socket.end();
  });
  socket.on("close", () => got.startsWith("-") && console.log(got.trim()));
} else {
  serve();
}

function serve() {
  createServer((socket) => {
    let got = "";
    socket.setEncoding("latin1");
    socket.on("error", () => {});
    socket.on("close", () => clients.delete(socket));
    socket.on("data", (more) => {
      got += more;
      for (;;) {
        const head = /^\*(\d+)\r\n/.exec(got);
        if (!head) return;
        const words = [];
        let at = head[0].length;
        while (words.length < Number(head[1])) {
          const size = /^\$(\d+)\r\n/.exec(got.slice(at));
          const from = at + (size?.[0].length ?? 0);
          if (!size || got.length < from + Number(size[1]) + 2) return; // the rest is on its way
          words.push(got.slice(from, from + Number(size[1])));
          at = from + Number(size[1]) + 2;
        }
        got = got.slice(at);
        socket.write(answer(socket, words));
      }
    });
  }).listen(0, "127.0.0.1", function () {
    console.log(this.address().port);
  });
}
