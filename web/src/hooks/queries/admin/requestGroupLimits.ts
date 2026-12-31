/**
 * Every access group's request terms, for the group cards and for moving
 * members between groups. Kept apart from ./requests, which is at its size
 * limit.
 */
import { useQuery } from "@tanstack/react-query";
import { captureProfileRequestContext } from "@/api/client";
import { adminAuthorityScope } from "@/api/v2/adminAuthority";
import {
  listAdminRequestGroupLimitsV2,
  type RequestGroupLimitSummary,
} from "@/api/v2/adminRequests";
import { adminKeys } from "../keys";
import { REQUESTS_STALE_TIME } from "../useRequests";

const NONE: ReadonlyMap<number, RequestGroupLimitSummary> = new Map();

function byGroup(
  limits: RequestGroupLimitSummary[],
): ReadonlyMap<number, RequestGroupLimitSummary> {
  return new Map(limits.map((limit) => [limit.group_id, limit]));
}

/**
 * Every access group's request approval and limit in one read, by group. An
 * editor that saves a group's terms reads them with useRequestGroupLimit
 * instead, which carries the validator the save sends.
 */
export function useRequestGroupLimits({ enabled = true }: { enabled?: boolean } = {}) {
  const context = captureProfileRequestContext();
  const { data, isLoading, isError } = useQuery({
    queryKey: adminKeys.requestGroupLimits(adminAuthorityScope(context)),
    queryFn: () => listAdminRequestGroupLimitsV2(context ?? undefined),
    select: byGroup,
    enabled,
    staleTime: REQUESTS_STALE_TIME,
    retry: false,
  });
  return { limits: data ?? NONE, isLoading, isError };
}
