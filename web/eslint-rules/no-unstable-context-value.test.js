import { RuleTester } from "eslint";
import tseslint from "typescript-eslint";
import { afterAll, describe, it } from "vitest";
import rule from "./no-unstable-context-value.js";

RuleTester.afterAll = afterAll;
RuleTester.describe = describe;
RuleTester.it = it;

const tester = new RuleTester({
  languageOptions: {
    parser: tseslint.parser,
    parserOptions: { ecmaFeatures: { jsx: true } },
  },
});

const invalid = (code) => ({ code, errors: [{ messageId: "unstable" }] });

tester.run("no-unstable-context-value", rule, {
  valid: [
    `function P() { const value = useMemo(() => ({ a }), [a]); return <AContext value={value} />; }`,
    `function P() { const [a, setA] = useState(0); return <AContext.Provider value={a} />; }`,
    // Made once, outside the component.
    `const VALUE = { a: 1 }; function P() { return <AContext.Provider value={VALUE} />; }`,
    `const p = <AContext value="plain" />;`,
    `const p = <AContext value={ready ? value : null} />;`,
    // Not a context provider.
    `const p = <Select value={{ id: 1 }} />;`,
    `const p = <AContext.Provider other={{ id: 1 }} value={value} />;`,
  ],
  invalid: [
    invalid(`const p = <AContext.Provider value={{ a, setA }} />;`),
    invalid(`const p = <AContext value={{ a, setA }} />;`),
    invalid(`const p = <ns.AContext value={[a, setA]} />;`),
    invalid(`const p = <AContext value={() => a} />;`),
    invalid(`const p = <AContext value={new Map()} />;`),
    invalid(`const p = <AContext value={{ a } as Value} />;`),
    invalid(`const p = <AContext value={ready ? { a } : null} />;`),
    invalid(`const p = <AContext value={given ?? { a }} />;`),
    invalid(`function P() { const value = { a }; return <AContext value={value} />; }`),
  ],
});
