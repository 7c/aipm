import type { components } from "./schema";

type Challenge = components["schemas"]["Challenge"];
type Assertion = components["schemas"]["Assertion"];
type PasskeyAdd = components["schemas"]["PasskeyAdd"];

/** Bytes the way they travel: base64url without padding. */
export function b64(buffer: ArrayBuffer): string {
  let text = "";
  for (const byte of new Uint8Array(buffer)) text += String.fromCharCode(byte);
  return btoa(text).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

export function bytes(text: string): ArrayBuffer {
  const raw = atob(text.replace(/-/g, "+").replace(/_/g, "/"));
  return Uint8Array.from(raw, (c) => c.charCodeAt(0)).buffer;
}

/** Says why there was no answer from the device, in words that help. */
export class NoAnswer extends Error {}

function noAnswer(err: unknown): NoAnswer {
  const name = err instanceof DOMException ? err.name : "";
  if (name === "NotAllowedError" || name === "AbortError") return new NoAnswer("The passkey was not used. Nothing has happened: you can try again.");
  if (name === "InvalidStateError") return new NoAnswer("This device has a passkey for the vault already.");
  if (name === "SecurityError") return new NoAnswer("The browser gives passkeys only to the vault's own address over https.");
  return new NoAnswer(`The passkey could not be used${err instanceof Error && err.message ? `: ${err.message}` : ""}.`);
}

const known = (challenge: Challenge) => challenge.credentials?.map((id) => ({ type: "public-key" as const, id: bytes(id) }));

/** Has the device sign a challenge, after it has checked a finger, a face or a PIN. */
export async function sign(challenge: Challenge): Promise<Assertion> {
  if (!navigator.credentials) throw new NoAnswer("This browser has no passkeys here: they need https.");
  let found: PublicKeyCredential;
  try {
    found = (await navigator.credentials.get({
      publicKey: { challenge: bytes(challenge.challenge), rpId: challenge.rp_id, allowCredentials: known(challenge), userVerification: "required", timeout: 120_000 },
    })) as PublicKeyCredential;
  } catch (err) {
    throw noAnswer(err);
  }
  const answer = found.response as AuthenticatorAssertionResponse;
  return {
    challenge_id: challenge.id,
    credential_id: b64(found.rawId),
    client_data: b64(answer.clientDataJSON),
    authenticator_data: b64(answer.authenticatorData),
    signature: b64(answer.signature),
  };
}

/** Makes a passkey on this device. */
export async function make(challenge: Challenge, name: string): Promise<PasskeyAdd> {
  if (!navigator.credentials) throw new NoAnswer("This browser has no passkeys here: they need https.");
  let made: PublicKeyCredential;
  try {
    made = (await navigator.credentials.create({
      publicKey: {
        challenge: bytes(challenge.challenge),
        rp: { id: challenge.rp_id, name: "AIPM Vault" },
        user: { id: new TextEncoder().encode("aipm-vault-owner"), name: "owner", displayName: "Owner of the vault" },
        // P-256, Ed25519 and RSA: what phones, security keys and Windows sign with.
        pubKeyCredParams: [-7, -8, -257].map((alg) => ({ type: "public-key" as const, alg })),
        authenticatorSelection: { residentKey: "required", requireResidentKey: true, userVerification: "required" },
        excludeCredentials: known(challenge) ?? [],
        timeout: 120_000,
      },
    })) as PublicKeyCredential;
  } catch (err) {
    throw noAnswer(err);
  }
  const answer = made.response as AuthenticatorAttestationResponse;
  const key = answer.getPublicKey();
  if (!key) throw new NoAnswer("This passkey is of a kind that the vault does not know.");
  return {
    name,
    challenge_id: challenge.id,
    credential_id: b64(made.rawId),
    public_key: b64(key),
    client_data: b64(answer.clientDataJSON),
    authenticator_data: b64(answer.getAuthenticatorData()),
  };
}

/** A name for the device this runs on, to start from. */
export function thisDevice(agent = navigator.userAgent): string {
  for (const [part, name] of [["iPhone", "iPhone"], ["iPad", "iPad"], ["Android", "Android phone"], ["Mac", "Mac"], ["Windows", "Windows computer"], ["Linux", "Linux computer"]] as const)
    if (agent.includes(part)) return name;
  return "This device";
}
