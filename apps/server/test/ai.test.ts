import { describe, expect, it } from "vitest";
import { explainAuthError, NO_KEY_MESSAGE } from "../src/ai.ts";

const message = (err: unknown) => {
  try {
    explainAuthError(err);
  } catch (e) {
    return (e as Error).message;
  }
  return "did not throw";
};

describe("explainAuthError", () => {
  it("turns the SDK's missing-credentials error into a fix-it message", () => {
    const sdk = new Error('Could not resolve authentication method. Expected one of apiKey, authToken, credentials, config, or profile to be set.');
    expect(message(sdk)).toBe(NO_KEY_MESSAGE);
  });

  it("passes other errors through unchanged", () => {
    const other = new Error("socket hang up");
    expect(message(other)).toBe("socket hang up");
  });
});
