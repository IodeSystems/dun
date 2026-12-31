// Scan its code's decoder (relay/scan.ts): with no BarcodeDetector, jsQR
// reads the link from a frame's pixels, here a picture of the QR Show a
// code draws (uqr, its options), no camera.

import { describe, expect, it } from "vitest";
import { encode } from "uqr";
import { decodePixels } from "./scan";

/** The QR of text as RGBA pixels, scale pixels a module, on a white field. */
export function qrPixels(text: string, scale = 4) {
  const q = encode(text, { ecc: "M", border: 2 });
  const w = q.size * scale;
  const data = new Uint8ClampedArray(w * w * 4).fill(255);
  for (let y = 0; y < w; y++)
    for (let x = 0; x < w; x++)
      if (q.data[Math.floor(y / scale)][Math.floor(x / scale)]) {
        const i = (y * w + x) * 4;
        data[i] = data[i + 1] = data[i + 2] = 0;
      }
  return { data, width: w, height: w };
}

describe("decodePixels", () => {
  it("reads the link Show a code draws", async () => {
    const link = "https://dun.example/#pair=AAECAwQFBgcICQoLDA0ODw";
    expect(await decodePixels(qrPixels(link))).toBe(link);
  });
  it("a frame with no QR: null", async () => {
    expect(await decodePixels({ data: new Uint8ClampedArray(64 * 64 * 4).fill(255), width: 64, height: 64 })).toBeNull();
  });
});
