// Every button that shows a label also shows an icon (docs/design-system.md,
// "Action Buttons"). The icon has to be there in every state: a spinner that
// only appears while saving leaves the button bare the rest of the time.
//
// Checked: <button>, AlertDialogAction/AlertDialogCancel, and every component
// named *Button. There is no baseline: a new exemption belongs here, with a
// reason, not in a disable comment. Not checked, because they are not a
// labelled action:
//   - a button without visible text, which is an icon button already;
//   - a control with another role (a tab, an option, a switch), or one with
//     aria-pressed or aria-current, which picks one of several values;
//   - a wrapper that only passes its children on; its callers are checked;
//   - a <button> used as a whole row or card: two or more pieces of text, or
//     a component of its own (artwork, a badge) beside the text;
//   - a link inside a translated sentence, whose text arrives as "chunks".

const BUTTON_NAME = /(?:^b|B)utton$|^AlertDialog(?:Action|Cancel)$/;
const ICON_NAME =
  /(?:Icon|Spinner|Avatar|Logo|Glyph|Poster|Thumbnail|Image|Artwork)$|^(?:icon|svg|img|picture)$/;
const HIDDEN_CLASS = /(?:^|\s)sr-only(?:\s|$)/;
// Parts of a composite widget. ARIA names them by another role than button.
const OTHER_ROLES = new Set([
  "checkbox",
  "combobox",
  "gridcell",
  "link",
  "menuitem",
  "menuitemcheckbox",
  "menuitemradio",
  "option",
  "radio",
  "row",
  "slider",
  "switch",
  "tab",
  "treeitem",
]);

// Text that is the caller's or the translated sentence's, not this button's.
const PASSED_ON = new Set(["children", "chunks"]);

function lastName(node) {
  if (node.type === "JSXIdentifier" || node.type === "Identifier") return node.name;
  if (node.type === "JSXMemberExpression") return node.property.name;
  if (node.type === "MemberExpression" && !node.computed) return node.property.name;
  return "";
}

function attribute(opening, name) {
  return opening.attributes.find((attr) => attr.type === "JSXAttribute" && attr.name.name === name);
}

// Every string the attribute can evaluate to, e.g. both sides of a ternary.
function strings(node) {
  if (!node) return [];
  switch (node.type) {
    case "JSXExpressionContainer":
      return strings(node.expression);
    case "Literal":
      return typeof node.value === "string" ? [node.value] : [];
    case "ConditionalExpression":
      return [...strings(node.consequent), ...strings(node.alternate)];
    case "TemplateLiteral":
      return node.quasis.map((quasi) => quasi.value.cooked ?? "");
    case "CallExpression":
      return node.arguments.flatMap(strings);
    default:
      return [];
  }
}

export default {
  meta: {
    type: "suggestion",
    schema: [],
    docs: { description: "Require an icon in every button that shows a label" },
    messages: {
      missing:
        "This button shows a label without an icon. Put a Lucide icon before the label (see the action → icon map in web/docs/design-system.md), and keep one there in every state.",
    },
  },
  create(context) {
    // Local names of lucide-react icons, and of components in this file.
    const lucide = new Set();
    const local = new Map();
    const buttons = [];
    const resolving = new Set();

    // True when the node draws an icon whichever way its conditions go.
    function hasIcon(node) {
      if (!node) return false;
      switch (node.type) {
        case "JSXElement": {
          const name = lastName(node.openingElement.name);
          if (lucide.has(name) || ICON_NAME.test(name)) return true;
          const icon = attribute(node.openingElement, "icon");
          if (icon) return true;
          return node.children.some(hasIcon) || componentHasIcon(name);
        }
        case "JSXFragment":
          return node.children.some(hasIcon);
        case "JSXExpressionContainer":
          return hasIcon(node.expression);
        case "ConditionalExpression":
          return hasIcon(node.consequent) && hasIcon(node.alternate);
        case "LogicalExpression":
          return node.operator !== "&&" && hasIcon(node.left) && hasIcon(node.right);
        case "Identifier": {
          if (/icon$/i.test(node.name)) return true;
          return throughConst(node, hasIcon, false);
        }
        case "MemberExpression":
          return /icon$/i.test(lastName(node));
        case "ArrowFunctionExpression":
        case "FunctionExpression":
          return returns(node).length > 0 && returns(node).every(hasIcon);
        case "CallExpression":
          return /icon$/i.test(lastName(node.callee));
        case "TSAsExpression":
        case "TSNonNullExpression":
          return hasIcon(node.expression);
        default:
          return false;
      }
    }

    // Follows `const content = <>…</>` to what it holds.
    function throughConst(node, check, fallback) {
      let scope = context.sourceCode.getScope(node);
      while (scope && !scope.set.has(node.name)) scope = scope.upper;
      const definition = scope?.set.get(node.name)?.defs[0];
      const init = definition?.type === "Variable" ? definition.node.init : null;
      if (definition?.parent?.kind !== "const" || definition.node.id.type !== "Identifier") {
        return fallback;
      }
      if (!init || !/^(?:JSX|Conditional|Logical)/.test(init.type) || resolving.has(init)) {
        return fallback;
      }
      resolving.add(init);
      const found = check(init);
      resolving.delete(init);
      return found;
    }

    // A component of the same file counts when all its returns draw an icon.
    function componentHasIcon(name) {
      const fn = local.get(name);
      if (!fn || resolving.has(name)) return false;
      resolving.add(name);
      const returned = returns(fn);
      const found = returned.length > 0 && returned.every(hasIcon);
      resolving.delete(name);
      return found;
    }

    function returns(fn) {
      if (fn.body.type !== "BlockStatement") return [fn.body];
      const out = [];
      const visit = (node) => {
        if (!node || typeof node.type !== "string") return;
        if (/Function/.test(node.type)) return;
        if (node.type === "ReturnStatement") {
          if (node.argument) out.push(node.argument);
          return;
        }
        for (const key of context.sourceCode.visitorKeys[node.type] ?? []) {
          for (const child of [node[key]].flat()) visit(child);
        }
      };
      visit(fn.body);
      return out;
    }

    // True when the node can show text to a sighted user.
    function hasText(node) {
      if (!node) return false;
      switch (node.type) {
        case "JSXText":
          return node.value.trim() !== "";
        case "JSXElement": {
          const className = attribute(node.openingElement, "className");
          if (className && strings(className.value).some((text) => HIDDEN_CLASS.test(text))) {
            return false;
          }
          return node.children.some(hasText);
        }
        case "JSXFragment":
          return node.children.some(hasText);
        case "JSXExpressionContainer":
          return hasText(node.expression);
        case "ConditionalExpression":
          return hasText(node.consequent) || hasText(node.alternate);
        case "LogicalExpression":
          return hasText(node.right) || (node.operator !== "&&" && hasText(node.left));
        case "Literal":
          return (
            node.value !== null &&
            typeof node.value !== "boolean" &&
            String(node.value).trim() !== ""
          );
        case "JSXEmptyExpression":
          return false;
        case "Identifier":
          return node.name !== "undefined" && !hasIcon(node) && throughConst(node, hasText, true);
        case "ArrowFunctionExpression":
        case "FunctionExpression":
          return returns(node).some(hasText);
        default:
          return !hasIcon(node);
      }
    }

    function isPassedOn(node) {
      if (node.type === "JSXText") return node.value.trim() === "";
      return node.type === "JSXExpressionContainer" && PASSED_ON.has(lastName(node.expression));
    }

    // How many elements hold text of their own, the node itself included.
    function textBlocks(node) {
      let own = 0;
      const count = (child) => {
        switch (child.type) {
          case "JSXElement":
            return hasText(child) ? textBlocks(child) : 0;
          case "JSXFragment":
            return child.children.reduce((sum, inner) => sum + count(inner), 0);
          case "JSXExpressionContainer":
            return count(child.expression);
          case "LogicalExpression":
            return count(child.right);
          case "ConditionalExpression":
            return Math.max(count(child.consequent), count(child.alternate));
          default:
            if (hasText(child)) own = 1;
            return 0;
        }
      };
      return node.children.reduce((sum, child) => sum + count(child), 0) + own;
    }

    // <ChannelBadge />, <EpisodeStill />: a drawing this file cannot see into.
    function hasOwnComponent(node) {
      if (node.type === "JSXExpressionContainer") return hasOwnComponent(node.expression);
      if (node.type === "LogicalExpression") return hasOwnComponent(node.right);
      if (node.type === "ConditionalExpression") {
        return hasOwnComponent(node.consequent) || hasOwnComponent(node.alternate);
      }
      if (node.type !== "JSXElement") return false;
      const name = lastName(node.openingElement.name);
      if (/^[A-Z]/.test(name) && !node.children.length && !lucide.has(name)) return true;
      return node.children.some(hasOwnComponent);
    }

    function isRowOrCard(node) {
      if (lastName(node.openingElement.name) !== "button") return false;
      return textBlocks(node) > 1 || node.children.some(hasOwnComponent);
    }

    return {
      ImportDeclaration(node) {
        if (node.source.value !== "lucide-react") return;
        for (const specifier of node.specifiers) lucide.add(specifier.local.name);
      },
      FunctionDeclaration(node) {
        if (node.id) local.set(node.id.name, node);
      },
      VariableDeclarator(node) {
        if (node.id.type === "Identifier" && /Function/.test(node.init?.type ?? "")) {
          local.set(node.id.name, node.init);
        }
      },
      JSXElement(node) {
        if (BUTTON_NAME.test(lastName(node.openingElement.name))) buttons.push(node);
      },
      "Program:exit"() {
        for (const node of buttons) {
          const { openingElement } = node;
          const role = attribute(openingElement, "role");
          if (role && strings(role.value).some((value) => OTHER_ROLES.has(value))) continue;
          if (attribute(openingElement, "aria-pressed")) continue;
          if (attribute(openingElement, "aria-current")) continue;
          if (!node.children.some(hasText) || node.children.every(isPassedOn)) continue;
          if (attribute(openingElement, "icon") || node.children.some(hasIcon)) continue;
          if (isRowOrCard(node)) continue;
          context.report({ node: openingElement, messageId: "missing" });
        }
      },
    };
  },
};
