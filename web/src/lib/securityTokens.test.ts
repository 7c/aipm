import { describe, expect, it } from "vitest";
import { addressesOf, endOf, ENDS, masked, scopeWords, STATE } from "./securityTokens";

describe("what the page says and sends of a token for the Security list", () => {
  it("counts an end from now, and has none for no end", () => {
    const now = new Date("2026-12-31T10:00:00Z");
    expect(endOf("never", now)).toBeNull();
    expect(endOf("1", now)).toBe("2027-01-01T10:00:00.000Z");
    expect(endOf("30", now)).toBe("2027-01-30T10:00:00.000Z");
    expect(endOf("what", now)).toBeNull();
    expect(ENDS[0]!.label).toBe("No end");
  });

  it("parts the addresses that were typed at commas and spaces", () => {
    expect(addressesOf(" 203.0.113.7, 198.51.100.0/24\n2001:db8::/32 ;")).toEqual(["203.0.113.7", "198.51.100.0/24", "2001:db8::/32"]);
    expect(addressesOf("  ")).toEqual([]);
  });

  it("says what a token may do, and how it stands, without amber", () => {
    expect(scopeWords({ scopes: ["read", "write"] })).toBe("reads and writes");
    expect(scopeWords({ scopes: ["read"] })).toBe("reads only");
    expect(scopeWords({ scopes: ["write"] })).toBe("writes only");
    expect(Object.values(STATE).map((s) => s.tone)).not.toContain("warn");
  });

  it("hides all of a value but its end", () => {
    expect(masked("aipmsec_0123456789abcdef")).toBe("aipmsec_••••••••••••cdef");
    expect(masked("aipmsec_0123456789abcdef")).not.toContain("0123");
  });
});
