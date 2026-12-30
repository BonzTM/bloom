import { expect, it } from "@jest/globals";
import { encodeQr } from "./qr.js";

function rows(text: string): string[] {
  return (encodeQr(text) ?? []).map((row) =>
    row.map((dark) => (dark ? "1" : "0")).join(""),
  );
}

// Every expected value here was read back by an independent QR decoder.
it("encodes a short text module for module", () => {
  expect(rows("HELLO")).toEqual([
    "111111101101001111111",
    "100000100110101000001",
    "101110100111101011101",
    "101110101001001011101",
    "101110101000101011101",
    "100000101011001000001",
    "111111101010101111111",
    "000000001111100000000",
    "100010111111011111001",
    "000111001011100101111",
    "101100101011001110010",
    "111001000100011010000",
    "001011100100111000110",
    "000000001110111001011",
    "111111101100110001010",
    "100000100001100100010",
    "101110101001001110101",
    "101110100001100001011",
    "101110100111001111000",
    "100000100100011000000",
    "111111101000111110101",
  ]);
});

// A plain checksum: enough to notice any module changing.
function checksum(text: string): number {
  let sum = 0;
  for (const character of rows(text).join("")) {
    sum = (sum * 31 + (character === "1" ? 1 : 2)) % 1_000_000_007;
  }
  return sum;
}

it.each([
  // One block, several blocks, version information, and a long length field.
  ["https://bloom.example/invite/ABCDEFGHIJKLMNOPQRSTUVWXYZ", 33, 608189597],
  [`https://${"a".repeat(92)}`, 41, 467657323],
  [`https://${"b".repeat(112)}`, 45, 989189786],
  [`https://${"c".repeat(205)}`, 57, 43424376],
])("encodes %s", (text, size, sum) => {
  const matrix = encodeQr(text);
  expect(matrix).toHaveLength(size);
  expect(matrix?.every((row) => row.length === size)).toBe(true);
  expect(checksum(text)).toBe(sum);
});

it("gives up on text that does not fit", () => {
  expect(encodeQr("x".repeat(213))).toHaveLength(57);
  expect(encodeQr("x".repeat(214))).toBeUndefined();
});
