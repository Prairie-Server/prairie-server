import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { getAdminUserSecondFactors, resetAdminUserSecondFactors } from "@/api/v2/adminUsers";

const secondFactorsKey = (id: number) => ["admin", "users", id, "second-factors"] as const;

export function useAdminUserSecondFactors(id: number) {
  return useQuery({
    queryKey: secondFactorsKey(id),
    queryFn: () => getAdminUserSecondFactors(id),
  });
}

/** Lets a person who lost their authenticator app and passkeys back in with their password. */
export function useResetAdminUserSecondFactors() {
  const queryClient = useQueryClient();
  return useMutation({
    retry: false,
    mutationFn: (id: number) => resetAdminUserSecondFactors(id),
    onSettled: (_result, _error, id) =>
      queryClient.invalidateQueries({ queryKey: secondFactorsKey(id) }),
  });
}
