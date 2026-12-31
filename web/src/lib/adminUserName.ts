import type { AdminUser } from "@/api/types";

type NamedAccount = Pick<AdminUser, "username" | "primary_profile">;

/** The name to show for an account: its primary profile's, or its username. */
export function adminUserName(user: NamedAccount): string {
  return user.primary_profile?.name || user.username;
}

/** The username to show beside the name, or nothing when it would only repeat it. */
export function adminUserLogin(user: NamedAccount): string | undefined {
  const same =
    adminUserName(user).localeCompare(user.username, undefined, { sensitivity: "accent" }) === 0;
  return same ? undefined : user.username;
}

/** Whether an account's name, username or email contains the lower-cased `needle`. */
export function adminUserMatches(
  user: NamedAccount & Pick<AdminUser, "email">,
  needle: string,
): boolean {
  return [adminUserName(user), user.username, user.email].some((value) =>
    value?.toLocaleLowerCase().includes(needle),
  );
}
