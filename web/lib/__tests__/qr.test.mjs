import { test } from "node:test";
import assert from "node:assert/strict";
import { encodeQr, QR_MAX_VERSION } from "../qr.ts";

test("a QR symbol selects the same mask and modules when the mask is explicitly requested", () => {
  const short = encodeQr("Aven");
  assert.equal(short.mask, 2);
  assert.equal(short.modules[0].map(Number).join(""), "111111100010101111111");
  for (let v = 1; v <= QR_MAX_VERSION; v++) {
    const code = encodeQr("서울", { minVersion: v });
    assert.equal(code.size, v * 4 + 17);
    assert.deepEqual(code, encodeQr("서울", { minVersion: v, mask: code.mask }));
    assert.ok(code.modules.every(row => row.length === code.size && row.every(cell => typeof cell === "boolean")));
  }
  assert.throws(() => encodeQr("a".repeat(214)));
});
