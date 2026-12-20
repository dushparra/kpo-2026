import test from "node:test";
import assert from "node:assert/strict";
import { parseAmount, normalizeUser, formatMoney } from "./web/app.mjs";

test("rubles convert to exact integer kopecks within API bounds", () => {
  for (const [input, expected] of [
    ["0,01", 1],
    ["0.29", 29],
    ["1", 100],
    ["1 234,5", 123450],
    ["90000000000000", 9_000_000_000_000_000],
  ]) {
    assert.equal(parseAmount(input), expected);
  }
  for (const input of [
    "",
    "NaN",
    "Infinity",
    "-1",
    "0",
    "1e3",
    "1.001",
    "1,2.3",
    "90000000000000,01",
  ]) {
    assert.throws(() => parseAmount(input));
  }
});

test("user IDs retain uint64 precision and reject invalid values", () => {
  assert.equal(normalizeUser(" 000101 "), "101");
  assert.equal(normalizeUser("18446744073709551615"), "18446744073709551615");
  for (const input of ["0", "-1", "1.2", "1e3", "", "18446744073709551616"]) {
    assert.throws(() => normalizeUser(input));
  }
});

test("large balances keep both kopeck digits when displayed", () => {
  assert.equal(
    formatMoney(8999999999999999).replace(/\s/g, ""),
    "89999999999999,99₽",
  );
  assert.equal(formatMoney(1).replace(/\s/g, ""), "0,01₽");
});
