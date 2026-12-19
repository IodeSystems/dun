// The System dialog's History says where an approval came from
// (acpsys.Approval.From), in one muted phrase.
import { describe, expect, it } from "vitest";
import { approvedHow } from "./syscalls";

describe("approvedHow", () => {
  it("names the approval and where it came from", () => {
    expect(approvedHow({ method: "" })).toBe("the start");
    expect(approvedHow({ method: "totp" })).toBe("approved by the code");
    expect(approvedHow({ method: "totp", from: "unknown" })).toBe("approved by the code");
    expect(approvedHow({ method: "totp", from: "shell" })).toBe("approved by the code at a host's shell");
    expect(approvedHow({ method: "passkey", from: "own", origin: "http://0123456789abcdef0123456789abcdef.localhost:7477" })).toBe("approved by passkey at a host's own desk");
    expect(approvedHow({ method: "passkey", from: "hosted", origin: "https://0123456789abcdef0123456789abcdef.app.dun" })).toBe("approved by passkey from app.dun");
    expect(approvedHow({ method: "passkey", from: "hosted" })).toBe("approved by passkey from a hosted desk");
  });
});
