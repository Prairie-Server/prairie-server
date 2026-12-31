import { RuleTester } from "eslint";
import tseslint from "typescript-eslint";
import { afterAll, describe, it } from "vitest";

import rule from "./no-raw-status-label.js";

RuleTester.afterAll = afterAll;
RuleTester.describe = describe;
RuleTester.it = it;

const tester = new RuleTester({
  languageOptions: {
    parser: tseslint.parser,
    parserOptions: { ecmaFeatures: { jsx: true } },
  },
});

const code = { messageId: "code" };

tester.run("no-raw-status-label", rule, {
  valid: [
    `<Badge>{t(STATUS_LABELS[run.status])}</Badge>`,
    `<Badge>{label ? t(label) : humanizeCode(run.status)}</Badge>`,
    `<Badge>{run.status === "failed" && <X />}</Badge>`,
    `<Badge variant={run.status}>{name}</Badge>`,
    // An element or text held in a variable that happens to have the name.
    `<p>{status}</p>`,
    // A message that selects its wording on the value.
    `t("reader.notes.kind", { kind: annotation.kind })`,
    `t("requests.route", { media_type: route.media_type })`,
    `t("filters.watch", { status: state.watchStatus })`,
    // An HTTP status is a number, and a form error is text.
    `t("errors.failed", { status: response.status })`,
    `<p role="alert">{errors.type}</p>`,
    `<p className="first-letter:uppercase">{label}</p>`,
    `capitalize(name)`,
    `code.replace(/-/g, "+").replace(/_/g, "/")`,
  ],
  invalid: [
    { code: `<Badge>{run.status}</Badge>`, errors: [code] },
    { code: `<Badge>{run?.status}</Badge>`, errors: [code] },
    { code: `<Badge>{label ?? run.status}</Badge>`, errors: [code] },
    { code: `<Badge>{label ? t(label) : runtime.state}</Badge>`, errors: [code] },
    { code: `<Badge>{open && user.role}</Badge>`, errors: [code] },
    { code: "<p>{`${run.status} · ${name}`}</p>", errors: [code] },
    { code: `<p>{"Status: " + run.status}</p>`, errors: [code] },
    { code: `t("admin.status", { status: run.status })`, errors: [code] },
    { code: `t("sync.done", { status: job.syncStatus })`, errors: [code] },
    {
      code: `<p className="text-sm md:capitalize">{label}</p>`,
      output: `<p className="text-sm md:first-letter:uppercase">{label}</p>`,
      errors: [{ messageId: "capitalize" }],
    },
    { code: `value.replaceAll("_", " ")`, errors: [{ messageId: "replace" }] },
    { code: `value.replace(/_/g, " ")`, errors: [{ messageId: "replace" }] },
    { code: `value.replace(/[_-]+/g, " ")`, errors: [{ messageId: "replace" }] },
  ],
});
