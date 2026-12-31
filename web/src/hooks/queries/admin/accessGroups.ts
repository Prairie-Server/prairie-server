import { useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { captureProfileRequestContext } from "@/api/client";
import type { AccessGroupInput } from "@/api/types";
import { adminAuthorityScope, type AdminAuthority } from "@/api/v2/adminAuthority";
import {
  getAccessGroupCapabilities,
  accessGroupScope,
  captureAccessGroupAuthority,
  createAccessGroup,
  deleteAccessGroup,
  listAccessGroups,
  updateAccessGroup,
  type AccessGroupEditor,
} from "@/api/v2/accessGroups";
import { adminKeys } from "../keys";
import { adminTvAccessKeys } from "./tvAccess";

export const accessGroupsKey = (scope = accessGroupScope()) => [...adminKeys.accessGroups(), scope];
export function useAccessGroups({ enabled = true }: { enabled?: boolean } = {}) {
  const context = captureProfileRequestContext();
  const scope = accessGroupScope(context);
  return useQuery({
    queryKey: accessGroupsKey(scope),
    queryFn: () => listAccessGroups(context ?? captureAccessGroupAuthority()),
    enabled: enabled && context !== null,
    retry: false,
    staleTime: 30_000,
  });
}
/** The lists that hold one entry per group: request terms and Live TV access. */
function invalidateGroupLists(queryClient: QueryClient, profileContext: AdminAuthority) {
  const scope = adminAuthorityScope(profileContext);
  void queryClient.invalidateQueries({ queryKey: adminKeys.requestGroupLimits(scope) });
  void queryClient.invalidateQueries({ queryKey: adminTvAccessKeys.groups(scope) });
}
export function useCreateAccessGroup() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      body,
      profileContext,
    }: {
      body: AccessGroupInput;
      profileContext: ReturnType<typeof captureAccessGroupAuthority>;
    }) => createAccessGroup(body, profileContext),
    retry: false,
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: accessGroupsKey(accessGroupScope(variables.profileContext)),
      });
      invalidateGroupLists(queryClient, variables.profileContext);
    },
  });
}
export function useUpdateAccessGroup() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ editor, body }: { editor: AccessGroupEditor; body: AccessGroupInput }) =>
      updateAccessGroup(editor, body),
    retry: false,
    onSuccess: (_data, { editor }) => {
      void queryClient.invalidateQueries({
        queryKey: accessGroupsKey(accessGroupScope(editor.profileContext)),
      });
      void queryClient.invalidateQueries({
        queryKey: [...adminKeys.users(), accessGroupScope(editor.profileContext)],
      });
    },
  });
}
export function useDeleteAccessGroup() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: deleteAccessGroup,
    retry: false,
    onSuccess: (_data, editor) => {
      invalidateGroupLists(queryClient, editor.profileContext);
      // The delete revokes the group's expired invitations.
      void queryClient.invalidateQueries({
        queryKey: [...adminKeys.invitations(), accessGroupScope(editor.profileContext)],
        exact: true,
      });
      void queryClient.invalidateQueries({
        queryKey: accessGroupsKey(accessGroupScope(editor.profileContext)),
      });
      void queryClient.invalidateQueries({
        queryKey: [...adminKeys.users(), accessGroupScope(editor.profileContext)],
      });
    },
  });
}

export function useAccessGroupCapabilities() {
  const context = captureProfileRequestContext();
  return useQuery({
    queryKey: [...accessGroupsKey(accessGroupScope(context)), "capabilities"],
    queryFn: () => getAccessGroupCapabilities(context ?? captureAccessGroupAuthority()),
    enabled: context !== null,
    retry: false,
    staleTime: 30_000,
  });
}
