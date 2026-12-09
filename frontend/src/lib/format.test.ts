import { describe, expect, test } from "vitest"
import { errorMessage, formatClock, formatDuration, formatTimecode, parseTimecode } from "./format"

describe("formatDuration", () => {
  test.each([
    [0, "00:00"],
    [59.9, "00:59"],
    [61, "01:01"],
    [3599, "59:59"],
    [3600, "1:00:00"],
    [3725.4, "1:02:05"],
  ])("%s 秒 → %s", (sec, want) => {
    expect(formatDuration(sec)).toBe(want)
  })
})

test("formatClock は 24 時間表記の時刻にする", () => {
  expect(formatClock(new Date(2026, 11, 8, 14, 5, 9))).toBe("14:05:09")
  expect(formatClock(new Date(2026, 11, 8, 9, 0, 0).toISOString())).toBe("09:00:00")
})

test("errorMessage は Go から来た文字列のエラーもそのまま返す", () => {
  expect(errorMessage(new Error("boom"))).toBe("boom")
  expect(errorMessage("API キーが設定されていません")).toBe("API キーが設定されていません")
})

describe("formatTimecode と parseTimecode", () => {
  test.each([
    [0, "0:00.0"],
    [62.5, "1:02.5"],
    [59.96, "1:00.0"],
    [3725.43, "1:02:05.4"],
  ])("%s 秒 → %s", (sec, want) => {
    expect(formatTimecode(sec)).toBe(want)
    expect(parseTimecode(want)).toBeCloseTo(Math.round(sec * 10) / 10)
  })
  test.each([
    ["62.5", 62.5],
    ["1:02,25", 62.25],
    [" 0:05 ", 5],
    ["1:02:05", 3725],
  ])("%s → %s 秒", (text, want) => {
    expect(parseTimecode(text)).toBe(want)
  })
  test.each(["", "abc", "1:60", "1.5:00", "-1", "1:2:3:4", "1:"])("%s は読めない", (text) => {
    expect(parseTimecode(text)).toBeNull()
  })
})
