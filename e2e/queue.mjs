#!/usr/bin/env node
// A driver of one's own for the tests of the vault. Its service is a file beside it.
import { readFileSync, writeFileSync } from "node:fs";

const file = new URL(".state.json", import.meta.url);
const question = JSON.parse(readFileSync(0, "utf8"));

function answer() {
  if (question.do === "describe")
    return {
      protocol: 1, kind: "queue", title: "Message queue", address: "127.0.0.1:5999", connects: "On this machine only", renews: true,
      login: [{ name: "user", title: "Admin user", required: true }, { name: "password", title: "Password", secret: true, required: true }],
      rights: [
        { name: "level", title: "What it may do", required: true, choices: [{ value: "read", title: "Read" }, { value: "write", title: "Read and write" }] },
        { name: "queues", title: "Queues", required: true, patterns: true },
      ],
    };
  const is = JSON.parse(readFileSync(file, "utf8"));
  const { login, account, password, rights } = question;
  if (login.password !== is.password) return { problem: "the queue does not take this login" };
  if (question.do === "list") return { accounts: Object.keys(is.accounts).map((name) => ({ name, connections: 1 })) };
  if (question.do === "create") is.accounts[account] = { password, rights };
  const stays = question.do === "end" && is.accounts[account]?.password === "" ? "Its queue shop.orders.new is still there, with 3 messages" : undefined;
  if (question.do === "end") delete is.accounts[account];
  if (question.do === "renew") is.password = password;
  writeFileSync(file, JSON.stringify(is));
  return { stays };
}

console.log(JSON.stringify(answer()));
