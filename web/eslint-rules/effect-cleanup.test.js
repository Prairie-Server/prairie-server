import { RuleTester } from "eslint";
import tseslint from "typescript-eslint";
import { afterAll, describe, it } from "vitest";
import rule from "./effect-cleanup.js";

RuleTester.afterAll = afterAll;
RuleTester.describe = describe;
RuleTester.it = it;

const tester = new RuleTester({
  languageOptions: {
    parser: tseslint.parser,
    parserOptions: { ecmaFeatures: { jsx: true } },
  },
});

const effect = (body) => `useEffect(() => { ${body} }, []);`;
const invalid = (messageId, code) => ({ code, errors: [{ messageId }] });

tester.run("effect-cleanup", rule, {
  valid: [
    // Listeners.
    effect(
      `window.addEventListener("resize", fit); return () => window.removeEventListener("resize", fit);`,
    ),
    effect(
      `const c = new AbortController(); el.addEventListener("x", fit, { signal: c.signal }); return () => c.abort();`,
    ),
    effect(`el.addEventListener("load", fit, { once: true });`),
    effect(`const image = new Image(); image.addEventListener("load", show);`),
    // Closing the target ends its events.
    effect(
      `let socket = null; socket = open(); socket.addEventListener("open", ready); return () => socket?.close();`,
    ),
    // A handler declared outside the effect may remove itself.
    `const done = () => window.removeEventListener("pointerup", done); ${effect(`window.addEventListener("pointerup", done);`)}`,
    // Timers and frames.
    effect(`const id = setInterval(tick, 1000); return () => clearInterval(id);`),
    effect(`let id = 0; id = requestAnimationFrame(draw); return () => cancelAnimationFrame(id);`),
    effect(`await new Promise((resolve) => setTimeout(resolve, 10));`),
    // Kept in a ref: another effect or a callback may stop it.
    `${effect(`timer.current = window.setTimeout(hide, 10);`)} ${effect(`return () => window.clearTimeout(timer.current);`)}`,
    // Kept as a property: matched by the property's name.
    `${effect(`next.timeout = setTimeout(retry, 10); retryRef.current = next;`)} const stop = () => clearTimeout(retryRef.current?.timeout);`,
    // Handed on.
    effect(`return track(setTimeout(hide, 10));`),
    // Observers, sockets and subscriptions.
    effect(`const o = new ResizeObserver(fit); o.observe(el); return () => o.disconnect();`),
    effect(`const s = new EventSource(url); return () => s.close();`),
    effect(`return store.subscribe(update);`),
    effect(`const off = store.subscribe(update); return () => off();`),
    // Outside an effect.
    `const onClick = () => { setTimeout(hide, 10); };`,
  ],
  invalid: [
    invalid("listener", effect(`window.addEventListener("resize", fit);`)),
    invalid("listener", effect(`addEventListener("resize", () => fit());`)),
    // Another function, another event.
    invalid(
      "listener",
      effect(
        `el.addEventListener("x", () => fit()); return () => el.removeEventListener("x", () => fit());`,
      ),
    ),
    invalid(
      "listener",
      effect(`el.addEventListener("x", fit); return () => el.removeEventListener("y", fit);`),
    ),
    invalid(
      "listener",
      effect(
        `const c = new AbortController(); el.addEventListener("x", fit, { signal: c.signal });`,
      ),
    ),
    // A handler of this effect has to be removed in this effect.
    invalid(
      "listener",
      `${effect(`const on = () => fit(); el.addEventListener("x", on);`)} const on = 1; el.removeEventListener("x", on);`,
    ),
    invalid("dropped", effect(`setInterval(tick, 1000);`)),
    invalid("dropped", effect(`const on = () => { requestAnimationFrame(draw); }; run(on);`)),
    invalid("dropped", `React.useLayoutEffect(() => { window.setTimeout(hide, 10); }, []);`),
    invalid("dropped", effect(`store.subscribe(update);`)),
    invalid("unreleased", effect(`const id = setTimeout(hide, 10); log(id);`)),
    invalid("unreleased", effect(`timer.current = setTimeout(hide, 10);`)),
    invalid("unreleased", effect(`next.timeout = setTimeout(retry, 10); clearTimeout(other.id);`)),
    // The wrong call for the resource.
    invalid(
      "unreleased",
      effect(`const id = requestAnimationFrame(draw); return () => clearTimeout(id);`),
    ),
    invalid("unreleased", effect(`const o = new ResizeObserver(fit); o.observe(el);`)),
    invalid("unreleased", effect(`const socket = new WebSocket(url); socket.onmessage = read;`)),
  ],
});
