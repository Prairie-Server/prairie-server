// Flags a context provider whose value is built again on every render. React compares the value
// by identity, so every component that reads the context renders again each time the provider
// does, whatever changed. It reports an object, array, function, class or `new` expression that
// is written:
// - inline in `<XContext.Provider value={{ … }}>` or React 19's `<XContext value={{ … }}>`;
// - in a branch of a conditional or logical expression there;
// - in a `const` of the component that the value names (`const value = { … }`).
//
// Known limits: a value from a function call (`value={makeValue()}`), and a `useMemo` whose own
// dependencies change on every render, are not reported.

const FRESH = {
  ObjectExpression: "object",
  ArrayExpression: "array",
  ArrowFunctionExpression: "function",
  FunctionExpression: "function",
  ClassExpression: "class",
  NewExpression: "object",
};

const TS_WRAPPERS = new Set([
  "TSAsExpression",
  "TSSatisfiesExpression",
  "TSNonNullExpression",
  "TSTypeAssertion",
]);

/** True for `XContext`, `ns.XContext` and anything ending in `.Provider`. */
function isProvider(name) {
  if (name.type === "JSXIdentifier") return name.name.endsWith("Context");
  if (name.type !== "JSXMemberExpression") return false;
  return name.property.name === "Provider" || name.property.name.endsWith("Context");
}

export default {
  meta: {
    type: "problem",
    docs: {
      description: "Keep a context provider's value the same between renders",
    },
    messages: {
      unstable:
        "This context value is a new {{kind}} on every render, so every reader of the context renders again. Wrap it in `useMemo` (`useCallback` for a function) with stable dependencies, or move a constant out of the component.",
    },
    schema: [],
  },
  create(context) {
    const { sourceCode } = context;

    // What `identifier` was set to, when it is a `const` made inside a function.
    function localConstInit(identifier) {
      for (let scope = sourceCode.getScope(identifier); scope; scope = scope.upper) {
        const variable = scope.set.get(identifier.name);
        if (!variable) continue;
        if (scope.type === "module" || scope.type === "global") return null;
        const def = variable.defs[0];
        if (def?.type !== "Variable" || def.parent.kind !== "const") return null;
        return def.node.id.type === "Identifier" ? def.node.init : null;
      }
      return null;
    }

    // The kind of new value `node` makes on every render, or null.
    function freshKind(node) {
      if (!node) return null;
      if (TS_WRAPPERS.has(node.type)) return freshKind(node.expression);
      if (node.type === "ConditionalExpression") {
        return freshKind(node.consequent) ?? freshKind(node.alternate);
      }
      if (node.type === "LogicalExpression") return freshKind(node.left) ?? freshKind(node.right);
      if (node.type === "Identifier") return freshKind(localConstInit(node));
      return FRESH[node.type] ?? null;
    }

    return {
      JSXAttribute(node) {
        if (node.name.name !== "value" || node.value?.type !== "JSXExpressionContainer") return;
        if (!isProvider(node.parent.name)) return;
        const kind = freshKind(node.value.expression);
        if (kind) context.report({ node, messageId: "unstable", data: { kind } });
      },
    };
  },
};
