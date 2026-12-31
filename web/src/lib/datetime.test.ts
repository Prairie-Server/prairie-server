import { execFileSync } from "node:child_process";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";

import { ENGLISH_APP_LOCALE, setAppLocale } from "@/lib/appLocale";
import {
  cachedFormat,
  deviceTimeZone,
  formatDate,
  formatDateTime,
  formatTime,
  getDateTimeFormatPreferences,
  isUsableTimeZone,
  parseCalendarDate,
  parseDateFormatPreference,
  parseTimeFormatPreference,
  preferredDateLocale,
  setDateTimeFormatPreferences,
  subscribeDateTimeFormatPreferences,
  type DateFormatPreference,
} from "@/lib/datetime";

const HALF_PAST_MIDNIGHT = new Date(2026, 0, 1, 0, 30);

function setFormats(formatLocale: string, dateFormat: DateFormatPreference = "auto") {
  setAppLocale({ ...ENGLISH_APP_LOCALE, formatLocale });
  setDateTimeFormatPreferences({ dateFormat, timeFormat: "auto" });
}

afterEach(() => {
  vi.restoreAllMocks();
  setDateTimeFormatPreferences({ dateFormat: "auto", timeFormat: "auto" });
  setAppLocale(ENGLISH_APP_LOCALE);
});

// A 24-hour clock keeps its leading zero ("00:30") where the locale's own
// short time has one, on the automatic clock as on the 24-hour setting
// (#5169). Intl's hour: "numeric" alone drops it ("0:30").
describe("formatTime", () => {
  it.each([
    { formatLocale: "en-GB", timeFormat: "auto", want: "00:30" },
    { formatLocale: "en-US", timeFormat: "24h", want: "00:30" },
    // Japanese writes its short time with a one-digit hour.
    { formatLocale: "ja-JP", timeFormat: "auto", want: "0:30" },
  ] as const)("$formatLocale, $timeFormat clock: $want", ({ formatLocale, timeFormat, want }) => {
    setAppLocale({ ...ENGLISH_APP_LOCALE, formatLocale });
    setDateTimeFormatPreferences({ dateFormat: "auto", timeFormat });
    expect(formatTime(HALF_PAST_MIDNIGHT)).toBe(want);
  });

  it("follows the device to another time zone while the app is open", () => {
    // A process of its own: a test worker cannot change the zone it runs in.
    const script = `
      const { formatDate, formatTime } = await import(process.argv[1]);
      const evening = Date.parse("2026-07-01T23:00:00Z");
      const say = () => console.log(formatDate(evening) + " " + formatTime(evening, { hourCycle: "h23" }));
      const { now } = Date;
      const later = (ms) => (Date.now = () => now() + ms);
      say();
      process.env.TZ = "Europe/Berlin";
      later(5_000);
      say();
      // A formatter first asked for in the moment after a change, and again once back.
      process.env.TZ = "America/New_York";
      formatDate(evening, "medium");
      process.env.TZ = "Europe/Berlin";
      later(10_000);
      console.log(formatDate(evening, "medium"));
      // A browser that cannot name its zone keeps its own time.
      Intl.DateTimeFormat.prototype.resolvedOptions = () => ({ timeZone: "Etc/Unknown" });
      later(15_000);
      say();`;
    const said = execFileSync(
      process.execPath,
      ["--no-warnings", "--input-type=module", "-e", script, path.resolve("src/lib/datetime.ts")],
      { env: { ...process.env, TZ: "America/New_York", LC_ALL: "en_US.UTF-8" }, encoding: "utf8" },
    );
    expect(said.trim().split("\n")).toEqual([
      "7/1/2026 19:00",
      "7/2/2026 01:00",
      "Jul 2, 2026",
      "7/2/2026 01:00",
    ]);
  });

  it("reformats cached timestamps when clock preference, locale, or time zone changes", () => {
    const instant = Date.parse("2026-01-02T18:30:05.000Z");
    setAppLocale({ ...ENGLISH_APP_LOCALE, formatLocale: "en-US" });
    expect(formatTime(instant, { timeZone: "UTC" })).toMatch(/^6:30\sPM$/);
    expect(formatTime(instant, { timeZone: "UTC", second: "2-digit" })).toMatch(/^6:30:05\sPM$/);
    expect(formatTime(instant, { timeZone: "Europe/Berlin" })).toMatch(/^7:30\sPM$/);

    setDateTimeFormatPreferences({ dateFormat: "auto", timeFormat: "24h" });
    expect(formatTime(instant, { timeZone: "UTC" })).toBe("18:30");

    setDateTimeFormatPreferences({ dateFormat: "auto", timeFormat: "auto" });
    setAppLocale({ ...ENGLISH_APP_LOCALE, formatLocale: "en-GB" });
    expect(formatTime(instant, { timeZone: "UTC" })).toBe("18:30");
  });
  it("keeps an hour style the caller asked for", () => {
    setAppLocale({ ...ENGLISH_APP_LOCALE, formatLocale: "ja-JP" });
    setDateTimeFormatPreferences({ dateFormat: "auto", timeFormat: "24h" });
    expect(formatTime(HALF_PAST_MIDNIGHT)).toBe("00:30");
    expect(formatTime(HALF_PAST_MIDNIGHT, { hour: "numeric" })).toBe("0:30");
  });

  it("starts the 12-hour clock at 12, not 0", () => {
    setAppLocale({ ...ENGLISH_APP_LOCALE, formatLocale: "en-US" });
    setDateTimeFormatPreferences({ dateFormat: "auto", timeFormat: "12h" });
    expect(formatTime(HALF_PAST_MIDNIGHT)).toMatch(/^12:30\sAM$/);
  });

  it("shows nothing for a time it cannot read", () => {
    expect(formatTime("not a time")).toBe("");
  });
});

describe("format preferences", () => {
  it("falls back to auto for a setting it does not know", () => {
    expect(parseDateFormatPreference("DD/MM/YYYY")).toBe("DD/MM/YYYY");
    expect(parseTimeFormatPreference("24h")).toBe("24h");
    for (const unknown of [null, undefined, "", "junk"]) {
      expect(parseDateFormatPreference(unknown)).toBe("auto");
      expect(parseTimeFormatPreference(unknown)).toBe("auto");
    }
  });

  it("tells subscribers about real changes only, until they unsubscribe", () => {
    const listener = vi.fn();
    const unsubscribe = subscribeDateTimeFormatPreferences(listener);

    setDateTimeFormatPreferences({ dateFormat: "auto", timeFormat: "24h" });
    expect(listener).toHaveBeenCalledTimes(1);
    setDateTimeFormatPreferences({ dateFormat: "auto", timeFormat: "24h" });
    expect(listener).toHaveBeenCalledTimes(1);

    unsubscribe();
    setDateTimeFormatPreferences({ dateFormat: "YYYY-MM-DD", timeFormat: "24h" });
    expect(listener).toHaveBeenCalledTimes(1);
    expect(getDateTimeFormatPreferences()).toEqual({ dateFormat: "YYYY-MM-DD", timeFormat: "24h" });
  });

  it("gives subscribers a new snapshot when the app locale changes", () => {
    const before = getDateTimeFormatPreferences();
    const listener = vi.fn();
    const unsubscribe = subscribeDateTimeFormatPreferences(listener);

    setAppLocale({ ...ENGLISH_APP_LOCALE, formatLocale: "en-GB" });

    expect(listener).toHaveBeenCalled();
    expect(getDateTimeFormatPreferences()).not.toBe(before);
    expect(getDateTimeFormatPreferences()).toEqual(before);
    unsubscribe();
  });
});

describe("parseCalendarDate", () => {
  it("reads a calendar date as local midnight", () => {
    expect(parseCalendarDate("2026-10-18")).toEqual(new Date(2026, 9, 18));
  });

  it("keeps the first century instead of moving it to the 1900s", () => {
    expect(parseCalendarDate("0050-01-02")?.getFullYear()).toBe(50);
  });

  it.each([null, undefined, "", "nope", "2026-10-18T00:00:00Z", "2026-02-30", "2026-13-01"])(
    "rejects %s",
    (value) => {
      expect(parseCalendarDate(value)).toBeNull();
    },
  );
});

describe("formatDate", () => {
  it.each([
    { dateFormat: "auto", numeric: "6/5/2026", medium: "Jun 5, 2026" },
    { dateFormat: "DD/MM/YYYY", numeric: "05/06/2026", medium: "5 Jun 2026" },
    { dateFormat: "MM/DD/YYYY", numeric: "06/05/2026", medium: "Jun 5, 2026" },
    { dateFormat: "YYYY-MM-DD", numeric: "2026-06-05", medium: "2026-06-05" },
  ] as const)("$dateFormat: $numeric, $medium", ({ dateFormat, numeric, medium }) => {
    setFormats("en-US", dateFormat);
    const day = new Date(2026, 5, 5, 15, 4);
    for (const value of ["2026-06-05", day, day.getTime()]) {
      expect(formatDate(value)).toBe(numeric);
      expect(formatDate(value, "medium")).toBe(medium);
    }
  });

  it("shows nothing for a date that does not exist", () => {
    expect(formatDate("2026-02-30")).toBe("");
    expect(formatDate("junk")).toBe("");
  });
});

describe("formatDateTime", () => {
  const AFTERNOON = new Date(2026, 5, 5, 15, 4, 5);

  it("shows a numeric date with seconds by default", () => {
    setFormats("en-US");
    expect(formatDateTime(AFTERNOON)).toMatch(/^6\/5\/2026, 3:04:05\sPM$/);
  });

  it("can show the month name and leave seconds out", () => {
    setFormats("en-US");
    expect(formatDateTime(AFTERNOON, { dateStyle: "medium", seconds: false })).toMatch(
      /^Jun 5, 2026, 3:04\sPM$/,
    );
  });

  it("shows nothing for a moment it cannot read", () => {
    expect(formatDateTime("junk")).toBe("");
  });
});

describe("preferredDateLocale", () => {
  it("follows the preferred field order, else the app's format locale", () => {
    setFormats("en-CA", "DD/MM/YYYY");
    expect(preferredDateLocale()).toBe("en-GB");
    setFormats("en-CA", "MM/DD/YYYY");
    expect(preferredDateLocale()).toBe("en-US");
    setFormats("en-CA", "YYYY-MM-DD");
    expect(preferredDateLocale()).toBe("en-CA");
  });
});

describe("time zones", () => {
  it("knows which zones this runtime can use", () => {
    expect(isUsableTimeZone("Europe/Berlin")).toBe(true);
    expect(isUsableTimeZone("Not/AZone")).toBe(false);
  });

  it.each([undefined, "Etc/Unknown"])("uses UTC when the browser reports %s", (timeZone) => {
    // The zone is read at most once a second, so move past the last reading.
    const later = Date.now() + 60_000 * (timeZone ? 2 : 1);
    vi.spyOn(Date, "now").mockReturnValue(later);
    vi.spyOn(Intl.DateTimeFormat.prototype, "resolvedOptions").mockReturnValue({
      timeZone,
    } as unknown as Intl.ResolvedDateTimeFormatOptions);

    expect(deviceTimeZone()).toBe("UTC");
  });

  it("names the device's own zone", () => {
    expect(deviceTimeZone()).toBe(Intl.DateTimeFormat().resolvedOptions().timeZone);
  });
});

describe("cachedFormat", () => {
  it("reuses a formatter until newer ones push it out", () => {
    const options: Intl.DateTimeFormatOptions = { timeZone: "UTC", year: "numeric" };
    const first = cachedFormat("en-US", options);
    expect(cachedFormat("en-US", { ...options })).toBe(first);

    const fields: Intl.DateTimeFormatOptions[] = [
      { year: "numeric" },
      { month: "long" },
      { day: "numeric" },
      { weekday: "long" },
      { era: "short" },
    ];
    // 26 zones x 5 fields: more than the 128 formatters it keeps.
    for (let offset = -14; offset <= 12; offset++) {
      if (offset === 0) continue;
      const timeZone = `Etc/GMT${offset > 0 ? "+" : ""}${offset}`;
      for (const field of fields) cachedFormat("en-US", { timeZone, ...field });
    }

    expect(cachedFormat("en-US", options)).not.toBe(first);
  });
});
