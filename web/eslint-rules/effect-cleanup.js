// Flags something an effect starts and never stops. It outlives the component, or piles up each
// time the effect runs again. Inside `useEffect`, `useLayoutEffect` and `useInsertionEffect`,
// including the functions written inside the effect, it checks:
// - `addEventListener`: needs `removeEventListener` with the same handler, or a `signal`;
// - `setInterval`, `setTimeout`, `requestAnimationFrame`, `requestIdleCallback`: need the
//   matching clear or cancel call on the id;
// - `new ResizeObserver` and the other observers: need `disconnect()`;
// - `new EventSource`, `WebSocket`, `BroadcastChannel`: need `close()`;
// - `x.subscribe(…)`: its result must be kept, since that is what unsubscribes.
//
// What is kept in a variable of the effect must be released inside the effect. What is kept
// anywhere else (a ref, a handler declared outside) may be released anywhere in the file. An id
// kept as a property (`retry.timeout`) is matched by the property's name. A resource that is
// returned, or passed to another function, is taken to be released there.
//
// Allowed without a release: a `once` listener, a listener on an object the effect made itself
// (`new Image()`) or closes itself (`socket.close()`, `lock.release()`), and a timer that settles
// a promise (`new Promise((resolve) => …)`).
//
// Known limits: the rule does not check that the release runs from the returned function, and it
// does not look into functions declared outside the effect or custom hooks.

const EFFECTS = new Set(["useEffect", "useLayoutEffect", "useInsertionEffect"]);

const TIMERS = {
  setInterval: "clearInterval",
  setTimeout: "clearTimeout",
  requestAnimationFrame: "cancelAnimationFrame",
  requestIdleCallback: "cancelIdleCallback",
};

const CLASSES = {
  ResizeObserver: "disconnect",
  IntersectionObserver: "disconnect",
  MutationObserver: "disconnect",
  PerformanceObserver: "disconnect",
  EventSource: "close",
  WebSocket: "close",
  BroadcastChannel: "close",
};

// Closing the object a listener is on ends its events too.
const CLOSERS = new Set(["close", "release", "terminate", "disconnect"]);

const GLOBALS = new Set(["window", "globalThis", "self"]);

const TS_WRAPPERS = new Set([
  "TSAsExpression",
  "TSSatisfiesExpression",
  "TSNonNullExpression",
  "TSTypeAssertion",
]);

const isFunction = (node) =>
  node?.type === "ArrowFunctionExpression" || node?.type === "FunctionExpression";

function unwrap(node) {
  while (node && (TS_WRAPPERS.has(node.type) || node.type === "ChainExpression")) {
    node = node.expression;
  }
  return node;
}

/** The global function or class a callee names: `setTimeout`, `window.setTimeout`. */
function globalName(callee) {
  if (callee.type === "Identifier") return callee.name;
  if (
    callee.type === "MemberExpression" &&
    !callee.computed &&
    callee.object.type === "Identifier" &&
    GLOBALS.has(callee.object.name)
  ) {
    return callee.property.name;
  }
  return null;
}

/** The method a callee names (`remove` in `x.remove`), or null. */
function methodName(callee) {
  return callee.type === "MemberExpression" && !callee.computed ? callee.property.name : null;
}

export default {
  meta: {
    type: "problem",
    docs: {
      description: "Stop in an effect's cleanup whatever the effect starts",
    },
    messages: {
      listener:
        "This effect adds a listener that nothing removes. Return a cleanup that calls `removeEventListener` with the same handler, or pass a `signal` that the cleanup aborts.",
      dropped:
        "This effect calls `{{start}}` and drops the result, so nothing can stop it. Keep the result and call `{{stop}}` in the cleanup the effect returns.",
      unreleased:
        "This effect calls `{{start}}` but nothing calls `{{stop}}` on `{{name}}`. Do that in the cleanup the effect returns.",
    },
    schema: [],
  },
  create(context) {
    const { sourceCode } = context;
    const text = (node) => sourceCode.getText(unwrap(node)).replaceAll("?.", ".");
    const calls = [];
    const starts = [];
    const effects = [];

    const within = (node, outer) =>
      node.range[0] >= outer.range[0] && node.range[1] <= outer.range[1];

    function variableOf(identifier) {
      for (let scope = sourceCode.getScope(identifier); scope; scope = scope.upper) {
        const variable = scope.set.get(identifier.name);
        if (variable) return variable;
      }
      return null;
    }

    /** The initial value of the variable `node` names, or null. */
    function initOf(node) {
      if (node?.type !== "Identifier") return null;
      const def = variableOf(node)?.defs[0];
      return def?.type === "Variable" ? unwrap(def.node.init) : null;
    }

    /** Tells whether an expression names what `target` keeps. */
    function matcher(target) {
      const property = methodName(target);
      if (!property || property === "current") return (node) => text(node) === text(target);
      return (node) => methodName(unwrap(node)) === property;
    }

    // Where the result of `node` goes: { dropped }, { name, local, matches } or null when
    // it is handed on.
    function destination(node, effect) {
      let child = node;
      let { parent } = node;
      while (TS_WRAPPERS.has(parent.type) || parent.type === "ChainExpression") {
        child = parent;
        parent = parent.parent;
      }
      if (parent.type === "ExpressionStatement") return { dropped: true };
      if (parent.type === "UnaryExpression" && parent.operator === "void") return { dropped: true };
      let target = null;
      if (parent.type === "VariableDeclarator" && parent.id.type === "Identifier") {
        target = parent.id;
      } else if (parent.type === "AssignmentExpression" && parent.right === child) {
        target = parent.left;
      }
      if (!target) return null;
      return { name: text(target), local: isLocal(target, effect), matches: matcher(target) };
    }

    /** True when the timer is written in the function given to `new Promise`. */
    function settlesPromise(node, effect) {
      for (let at = node.parent; at && at !== effect; at = at.parent) {
        if (
          isFunction(at) &&
          at.parent.type === "NewExpression" &&
          at.parent.callee.type === "Identifier" &&
          at.parent.callee.name === "Promise"
        ) {
          return true;
        }
      }
      return false;
    }

    function optionsStopListener(options, effect) {
      const resolved =
        options?.type === "Identifier" ? (initOf(options) ?? options) : unwrap(options);
      if (resolved?.type !== "ObjectExpression") return false;
      return resolved.properties.some((property) => {
        if (property.type !== "Property") return false;
        const key = property.key.name ?? property.key.value;
        if (key === "once") return property.value.value === true;
        if (key !== "signal") return false;
        // A controller made in this effect has to be aborted in it too.
        const signal = unwrap(property.value);
        const source = signal.type === "Identifier" ? initOf(signal) : signal;
        if (source?.type !== "MemberExpression") return true;
        const controller = initOf(source.object);
        if (controller?.type !== "NewExpression" || !within(controller, effect)) return true;
        return calls.some(
          (call) =>
            within(call, effect) &&
            methodName(call.callee) === "abort" &&
            text(call.callee.object) === text(source.object),
        );
      });
    }

    /** True when `node` names a variable declared inside `effect`. */
    function isLocal(node, effect) {
      const def = node.type === "Identifier" ? variableOf(node)?.defs[0] : null;
      return Boolean(def && within(def.node, effect));
    }

    /** True when the effect makes or closes the listener's target, so both go away together. */
    function ownTarget(callee, effect) {
      if (callee.type !== "MemberExpression") return false;
      const closed = calls.some(
        (call) =>
          within(call, effect) &&
          CLOSERS.has(methodName(call.callee)) &&
          text(call.callee.object) === text(callee.object),
      );
      if (closed) return true;
      const init = initOf(callee.object);
      if (!init || !within(init, effect)) return false;
      if (init.type === "NewExpression") return true;
      return init.type === "CallExpression" && methodName(init.callee) === "createElement";
    }

    function checkListener(node, effect) {
      const [, handler, options] = node.arguments;
      if (!handler || optionsStopListener(options, effect) || ownTarget(node.callee, effect))
        return;
      const local = isFunction(unwrap(handler)) || isLocal(unwrap(handler), effect);
      const removed = calls.some((call) => {
        const name = methodName(call.callee) ?? globalName(call.callee);
        if (name !== "removeEventListener" || (local && !within(call, effect))) return false;
        const [event, removedHandler] = call.arguments;
        if (!removedHandler || isFunction(unwrap(removedHandler))) return false;
        if (text(removedHandler) !== text(handler)) return false;
        const added = node.arguments[0];
        return event.type !== "Literal" || added.type !== "Literal" || event.value === added.value;
      });
      if (!removed) context.report({ node, messageId: "listener" });
    }

    function checkResult(node, effect, start, stop, isRelease) {
      const kept = destination(node, effect);
      if (!kept) return;
      if (kept.dropped) {
        context.report({ node, messageId: "dropped", data: { start, stop } });
        return;
      }
      const released = calls.some(
        (call) => (!kept.local || within(call, effect)) && isRelease(call, kept.matches),
      );
      if (!released) {
        context.report({ node, messageId: "unreleased", data: { start, stop, name: kept.name } });
      }
    }

    function check(node, effect) {
      const name = globalName(node.callee);
      if (node.type === "NewExpression") {
        const stop = CLASSES[name];
        checkResult(node, effect, `new ${name}`, `${stop}()`, (call, matches) => {
          return methodName(call.callee) === stop && matches(call.callee.object);
        });
      } else if (Object.hasOwn(TIMERS, name ?? "")) {
        if (settlesPromise(node, effect)) return;
        const stop = TIMERS[name];
        checkResult(node, effect, name, stop, (call, matches) => {
          const [id] = call.arguments;
          return globalName(call.callee) === stop && id && matches(id);
        });
      } else if (methodName(node.callee) === "subscribe") {
        if (destination(node, effect)?.dropped) {
          const data = { start: text(node.callee), stop: "the unsubscribe function" };
          context.report({ node, messageId: "dropped", data });
        }
      } else {
        checkListener(node, effect);
      }
    }

    return {
      CallExpression(node) {
        calls.push(node);
        const name = globalName(node.callee);
        const method = methodName(node.callee);
        if (
          EFFECTS.has(name ?? "") ||
          (EFFECTS.has(method ?? "") && text(node.callee.object) === "React")
        ) {
          if (isFunction(node.arguments[0])) effects.push(node.arguments[0]);
        }
        if (
          Object.hasOwn(TIMERS, name ?? "") ||
          name === "addEventListener" ||
          method === "addEventListener" ||
          method === "subscribe"
        ) {
          starts.push(node);
        }
      },
      NewExpression(node) {
        if (Object.hasOwn(CLASSES, globalName(node.callee) ?? "")) starts.push(node);
      },
      "Program:exit"() {
        for (const node of starts) {
          const effect = effects.find((candidate) => within(node, candidate));
          if (effect) check(node, effect);
        }
      },
    };
  },
};
