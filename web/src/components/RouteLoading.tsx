import type { ComponentProps } from "react";

import { LoadingMark } from "@/components/LoadingMark";
import { useT } from "@/i18n";

/** What a lazy route, and the admin layout while its text loads, show instead of a blank page. */
export function RouteLoading({ size }: Pick<ComponentProps<typeof LoadingMark>, "size">) {
  const t = useT();
  return <LoadingMark size={size} label={t("web.common.shell.loadingPage")} />;
}
