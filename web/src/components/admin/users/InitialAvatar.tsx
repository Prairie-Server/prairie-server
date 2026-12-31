import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { leadingGraphemes } from "@/lib/text";
import { cn } from "@/lib/utils";

const AVATAR_GRADIENTS = [
  "from-rose-500 to-orange-400",
  "from-indigo-500 to-violet-500",
  "from-emerald-500 to-teal-500",
  "from-amber-500 to-orange-600",
  "from-sky-500 to-blue-600",
] as const;

/** Shown when a name has no first character; a symbol, not text to translate. */
const NO_INITIAL = "?";

/** A round avatar image, or an initial on one of five gradients (picked by `seed`)
 * when there is no image or it fails to load. CSS upper-cases the initial so the
 * page language applies (Turkish "i" becomes "İ"), which `toUpperCase` would not. */
export function InitialAvatar({
  name,
  seed,
  src,
  size = "sm",
}: {
  name: string;
  seed: number;
  src?: string;
  size?: "sm" | "lg";
}) {
  const gradient = AVATAR_GRADIENTS[Math.abs(Math.trunc(seed)) % AVATAR_GRADIENTS.length];
  return (
    <Avatar aria-hidden="true" className={size === "lg" ? "size-14 sm:size-16" : "size-8"}>
      {src ? <AvatarImage src={src} alt="" /> : null}
      <AvatarFallback
        className={cn(
          "bg-gradient-to-br font-semibold text-white uppercase",
          gradient,
          size === "lg" ? "text-2xl sm:text-3xl" : "text-sm",
        )}
      >
        {leadingGraphemes(name.trim(), 1) || NO_INITIAL}
      </AvatarFallback>
    </Avatar>
  );
}
