// Gives the Chrome of a test a passkey device in software, over the DevTools protocol, and writes
// what the browser refuses (its content security policy, scripts that fail) into a file.
//
//   node e2e/passkey.mjs <devtools websocket url> <file for problems>
//
// It says "ready" once the device is there. The device lives as long as this program runs.
import { appendFileSync, writeFileSync } from "node:fs";

const [url, problems] = process.argv.slice(2);
writeFileSync(problems, "");
const socket = new WebSocket(url);
const waiting = new Map();
// A test asks for refusals (4xx) and starts the vault again while its page is open.
const expected = /status of 4\d\d|ERR_CONNECTION_REFUSED/;
let n = 0;

function send(method, params = {}, sessionId) {
  const id = ++n;
  socket.send(JSON.stringify({ id, method, params, sessionId }));
  return new Promise((resolve, reject) => waiting.set(id, { resolve, reject, method }));
}

socket.onmessage = ({ data }) => {
  const message = JSON.parse(data);
  if (message.id) {
    const one = waiting.get(message.id);
    waiting.delete(message.id);
    if (message.error) one.reject(new Error(`${one.method}: ${message.error.message}`));
    else one.resolve(message.result);
  } else if (message.method === "Log.entryAdded" && message.params.entry.level === "error" && !expected.test(message.params.entry.text)) {
    appendFileSync(problems, message.params.entry.text + "\n");
  } else if (message.method === "Runtime.exceptionThrown") {
    appendFileSync(problems, (message.params.exceptionDetails.exception?.description ?? message.params.exceptionDetails.text) + "\n");
  }
};
socket.onerror = () => {
  console.error("no connection to the browser");
  process.exit(1);
};
socket.onclose = () => process.exit(0);
socket.onopen = async () => {
  try {
    const { targetInfos } = await send("Target.getTargets");
    const page = targetInfos.find((t) => t.type === "page");
    const { sessionId } = await send("Target.attachToTarget", { targetId: page.targetId, flatten: true });
    await send("Log.enable", {}, sessionId);
    await send("Runtime.enable", {}, sessionId);
    await send("WebAuthn.enable", {}, sessionId);
    await send(
      "WebAuthn.addVirtualAuthenticator",
      { options: { protocol: "ctap2", transport: "internal", hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } },
      sessionId,
    );
    console.log("ready");
  } catch (err) {
    console.error(err.message);
    process.exit(1);
  }
};
