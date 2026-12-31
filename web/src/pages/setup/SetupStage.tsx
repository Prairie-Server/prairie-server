import {
  useCallback,
  useContext,
  useMemo,
  useState,
  type CSSProperties,
  type ReactNode,
} from "react";

import grain from "@/assets/setup/grain.webp";
import "@/styles/setup.css";
import "@/styles/setup-dialogs.css";

import { StageContext, type SetupScene, type SetupStep, type ShowScene } from "./setupScene";
import { fitSlotText, SLOT_LINE_HEIGHT } from "./slotText";

const ignoreScene: ShowScene = () => {};

/** Holds a screen that is mounted but not on show, and keeps it off the stage. */
export function OffStage({ hidden, children }: { hidden: boolean; children: ReactNode }) {
  const show = useContext(StageContext);
  return (
    <StageContext.Provider value={hidden ? ignoreScene : show}>
      <div hidden={hidden}>{children}</div>
    </StageContext.Provider>
  );
}

/** The sun stands in one place for each of these; the other steps share them. */
const VIEWS = ["account", "media", "choices"] as const;
type View = (typeof VIEWS)[number] | "ready";

function viewOf(step: SetupScene["step"]): View {
  if (step === "playback") return "media";
  return step === "backups" || step === "ai" ? "choices" : step;
}

interface StageState {
  view: View;
  progress: number;
  /** Kept for every view, so words don't blink out while it moves on. */
  words: Partial<Record<View, string[]>>;
}

/**
 * The scene every setup screen stands in: the Prairie icon at dusk, its play
 * button rising over dark hills like the sun, a little higher each step. It
 * outlives the screens, so the sun moves between them.
 */
export function SetupStage({ children }: { children: ReactNode }) {
  const [state, setState] = useState<StageState | null>(null);
  const show = useCallback<ShowScene>(({ step, words = [], progress = 0 }) => {
    const view = viewOf(step);
    setState((prev) => ({ view, progress, words: { ...prev?.words, [view]: words } }));
  }, []);
  return (
    <div className="setup">
      {state ? (
        <div
          className="setup-stage"
          data-step={state.view}
          style={{ "--setup-progress": state.progress } as CSSProperties}
          aria-hidden="true"
        >
          <div className="setup-wall">
            <div data-wall="account" />
            <div data-wall="media" />
            <div data-wall="choices" />
            <div data-wall="ready" />
          </div>
          <div className="setup-grain" style={{ backgroundImage: `url("${grain}")` }} />
          <Mark words={state.words} />
        </div>
      ) : null}
      <StageContext.Provider value={show}>{children}</StageContext.Provider>
    </div>
  );
}

function Mark({ words }: { words: StageState["words"] }) {
  return (
    <svg className="setup-mark" viewBox="0 0 1440 900" preserveAspectRatio="xMidYMax slice">
      <defs>
        <radialGradient id="setup-glow">
          <stop offset="0" stopColor="#ffe2ab" stopOpacity="0.5" />
          <stop offset="0.35" stopColor="#ffa420" stopOpacity="0.2" />
          <stop offset="1" stopColor="#ffa420" stopOpacity="0" />
        </radialGradient>
        <linearGradient id="setup-play" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#fff" stopOpacity="0.92" />
          <stop offset="1" stopColor="#ffd592" stopOpacity="0.78" />
        </linearGradient>
        <linearGradient id="setup-hill-far" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#0d3a38" />
          <stop offset="1" stopColor="#071a1c" />
        </linearGradient>
        <linearGradient id="setup-hill-near" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#092a2a" />
          <stop offset="0.6" stopColor="#05070d" />
        </linearGradient>
      </defs>
      <g className="setup-sun">
        <circle r="420" fill="url(#setup-glow)" />
        {/* The right-to-left layout mirrors the scene; play still points right. */}
        <path
          className="setup-upright"
          d="M-112 -128 a26 26 0 0 1 40 -22 L125 -23 a27 27 0 0 1 0 46 L-72 150 a26 26 0 0 1 -40 -22Z"
          fill="url(#setup-play)"
        />
      </g>
      <g className="setup-hills">
        <path
          d="M0 640 C160 590 300 560 440 566 C600 572 690 640 800 640 C960 640 1080 580 1220 584 C1310 588 1380 610 1440 630 V1300 H0Z"
          fill="url(#setup-hill-far)"
        />
        <path
          d="M0 700 C150 660 290 640 430 652 C600 668 700 720 830 712 C980 702 1060 654 1200 660 C1300 664 1380 690 1440 712 V1300 H0Z"
          fill="url(#setup-hill-near)"
        />
      </g>
      {VIEWS.map((view) => (
        <HillWords key={view} view={view} words={words[view]} />
      ))}
    </svg>
  );
}

let measuring: CanvasRenderingContext2D | null | undefined;

/** A text's width at size 1 in the interface font. */
function textWidth(text: string): number {
  measuring ??= document.createElement("canvas").getContext("2d");
  if (!measuring) return text.length * 0.56;
  measuring.font = '600 100px "Plus Jakarta Sans", sans-serif';
  return measuring.measureText(text).width / 100;
}

function HillWords({ view, words }: { view: (typeof VIEWS)[number]; words: string[] | undefined }) {
  const fitted = useMemo(() => fitSlotText(words ?? [], textWidth), [words]);
  if (!fitted) return null;
  const { lines, size } = fitted;
  const lineHeight = size * SLOT_LINE_HEIGHT;
  return (
    <g className="setup-words" data-view={view}>
      <g className="setup-upright">
        {lines.map((line, index) => (
          <text
            key={index}
            textAnchor="middle"
            fontSize={size}
            y={(index - (lines.length - 1) / 2) * lineHeight + size * 0.34}
          >
            {line}
          </text>
        ))}
      </g>
    </g>
  );
}
