// Flags a server code shown as text. A status, state, phase or role arrives as
// a code ("in_progress", "completed"), and printing it shows people the code:
// "Status: completed" instead of "Completed", in English whatever their
// language is.
//
// Look the value up in a map of translated labels, with `humanizeCode` from
// "@/lib/humanize" as the fallback for a value this build doesn't know:
//
//   {label ? t(label) : humanizeCode(run.status)}
//
// Flagged:
// - a code property as JSX text, in any branch: `{run.status}`,
//   `{label ?? run.status}`, `{`${run.status} now`}`;
// - a code property passed to `t()` as a placeholder. `kind`, `type`,
//   `media_type` and `watchStatus` are allowed there, because messages select their wording on
//   them;
// - the `capitalize` class, which fakes a label from a code and
//   capitalizes every word of a translated one. `first-letter:uppercase` is
//   fine;
// - `replaceAll("_", " ")` and its regex form, outside `humanize.ts`.

import { classParts, classTokenVisitors } from "./class-tokens.js";

/** Properties that hold a code, never text for people. So does any `…Status`. */
const CODE_PROPERTIES = new Set([
  "status",
  "state",
  "phase",
  "role",
  "kind",
  "type",
  "api_state",
  "event_type",
  "job_type",
  "media_type",
  "source_type",
  "task_type",
]);

/** Codes a message may select its wording on: `{kind, select, …}`. */
const SELECTORS = new Set(["kind", "type", "media_type", "watchStatus"]);

/** Objects whose `status` or `type` isn't a code: HTTP responses (a number) and form errors. */
const OTHER_OBJECTS = new Set(["res", "response", "errors"]);

/** The expressions whose value `node` can end up being, as text. */
function shownValues(node) {
  switch (node?.type) {
    case "ConditionalExpression":
      return [...shownValues(node.consequent), ...shownValues(node.alternate)];
    case "LogicalExpression":
      return node.operator === "&&"
        ? shownValues(node.right)
        : [...shownValues(node.left), ...shownValues(node.right)];
    case "TemplateLiteral":
      return node.expressions.flatMap(shownValues);
    case "BinaryExpression":
      return node.operator === "+" ? [...shownValues(node.left), ...shownValues(node.right)] : [];
    case "ChainExpression":
    case "TSAsExpression":
    case "TSNonNullExpression":
      return shownValues(node.expression);
    default:
      return node ? [node] : [];
  }
}

/** The name of the code property `node` reads, or null. */
function codeProperty(node) {
  if (node.type !== "MemberExpression" || node.computed) return null;
  if (node.object.type === "Identifier" && OTHER_OBJECTS.has(node.object.name)) return null;
  const { name } = node.property;
  return CODE_PROPERTIES.has(name) || name.endsWith("Status") ? name : null;
}

/** Whether a call turns underscores into spaces. */
function isUnderscoreReplace(node) {
  const { callee, arguments: args } = node;
  if (callee.type !== "MemberExpression") return false;
  if (!["replace", "replaceAll"].includes(callee.property.name)) return false;
  if (args.length !== 2 || args[1].type !== "Literal" || args[1].value !== " ") return false;
  const [from] = args;
  if (from.type !== "Literal") return false;
  return from.regex ? /^(?:\[[^\]]*_[^\]]*\]|_)\+?$/.test(from.regex.pattern) : from.value === "_";
}

export default {
  meta: {
    type: "problem",
    docs: { description: "Require readable, translated labels for server status codes" },
    fixable: "code",
    schema: [],
    messages: {
      code: "`{{ text }}` is a server code. Show a translated label for it, with humanizeCode() for unknown values.",
      capitalize:
        "`capitalize` changes every word, in any language. Use a proper label: {{ list }}.",
      replace: 'Use codeWords() or humanizeCode() from "@/lib/humanize".',
    },
  },
  create(context) {
    const report = (node) =>
      context.report({
        node,
        messageId: "code",
        data: { text: context.sourceCode.getText(node) },
      });

    return {
      ...classTokenVisitors(
        context,
        (token) => {
          const { variants, lead, utility, trail } = classParts(token);
          return utility === "capitalize"
            ? `${variants}first-letter:${lead}uppercase${trail}`
            : null;
        },
        "capitalize",
      ),
      JSXExpressionContainer(node) {
        if (node.parent.type === "JSXAttribute") return;
        for (const value of shownValues(node.expression)) {
          if (codeProperty(value)) report(value);
        }
      },
      CallExpression(node) {
        if (isUnderscoreReplace(node)) context.report({ node, messageId: "replace" });
        if (node.callee.type !== "Identifier" || node.callee.name !== "t") return;
        const values = node.arguments[1];
        if (values?.type !== "ObjectExpression") return;
        for (const property of values.properties) {
          if (property.type !== "Property") continue;
          for (const value of shownValues(property.value)) {
            const name = codeProperty(value);
            if (name && !SELECTORS.has(name)) report(value);
          }
        }
      },
    };
  },
};
