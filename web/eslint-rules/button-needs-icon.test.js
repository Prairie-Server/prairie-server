import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { RuleTester } from "eslint";
import tseslint from "typescript-eslint";
import { afterAll, describe, expect, it } from "vitest";

import rule from "./button-needs-icon.js";

RuleTester.afterAll = afterAll;
RuleTester.describe = describe;
RuleTester.it = it;

const tester = new RuleTester({
  languageOptions: {
    parser: tseslint.parser,
    parserOptions: { ecmaFeatures: { jsx: true } },
  },
});

const LUCIDE = `import { Save, Loader2 } from "lucide-react";\n`;

tester.run("button-needs-icon", rule, {
  valid: [
    `${LUCIDE}<Button><Save />{t("save")}</Button>`,
    `${LUCIDE}<Button>{saving ? <Loader2 /> : <Save />}{t("save")}</Button>`,
    `${LUCIDE}const label = <><Save /> {t("save")}</>; <Button>{label}</Button>`,
    `<Button><action.icon />{action.label}</Button>`,
    `<PillButton icon={Save}>{t("save")}</PillButton>`,
    // No visible label: an icon button already.
    `<Button aria-label="Save"><Thing /></Button>`,
    `<Button><Thing /><span className="sr-only">Save</span></Button>`,
    // One of several values, or part of another widget.
    `<button aria-pressed={on}>{t("week")}</button>`,
    `<button role="tab">{t("week")}</button>`,
    // The caller supplies the content.
    `<Button {...props}>{children}</Button>`,
    // A whole row or card.
    `<button><span>{title}</span><span>{year}</span></button>`,
    `<button><Still />{title}</button>`,
  ],
  invalid: [
    { code: `<Button>{t("save")}</Button>`, errors: 1 },
    { code: `<button>Save</button>`, errors: 1 },
    { code: `<AlertDialogCancel>{t("cancel")}</AlertDialogCancel>`, errors: 1 },
    { code: `<PillButton>{t("save")}</PillButton>`, errors: 1 },
    { code: `<Button aria-expanded={open}>{t("more")}</Button>`, errors: 1 },
    // An icon in only some states leaves the button bare in the others.
    { code: `${LUCIDE}<Button>{saving && <Loader2 />}{t("save")}</Button>`, errors: 1 },
    { code: `${LUCIDE}<Button>{saving ? <Loader2 /> : null}{t("save")}</Button>`, errors: 1 },
    // The row exemption is for raw <button> only.
    { code: `<Button><span>{title}</span><span>{year}</span></Button>`, errors: 1 },
  ],
});

// A button without an icon gets one; it does not get a comment.
it("is never switched off in the source", () => {
  const off = readdirSync("src", { recursive: true })
    .map((file) => join("src", file))
    .filter((file) => /\.tsx?$/.test(file))
    .filter((file) => /eslint-disable[^\n]*button-needs-icon/.test(readFileSync(file, "utf8")));
  expect(off).toEqual([]);
});
