# Two-step sign-in and passkeys

An account that signs in with a local password can add an authenticator app, which
turns on two-step sign-in, and can add passkeys. The store, codes and sign-in steps
live in `internal/auth` (`second_factor*.go`, `passkey*.go`). The wire contract is in
[auth-api.md](../auth-api.md#two-step-sign-in).

Factors belong to the login account, not to a profile. Only the account's primary
profile, in a session opened by the account's own sign-in, may change them.

## What turns two-step on

**Two-step sign-in is on exactly when an authenticator app is confirmed.** Setup
stores an unconfirmed secret, and the first correct code confirms it. Until then the
account signs in as before, so an abandoned setup locks nobody out. Recovery codes are
issued in the transaction that confirms the app.

**A passkey is a sign-in method, not a switch.** A passkey sign-in requires user
verification (a device PIN or biometric), so it proves two things by itself and needs
no password or code. When two-step is on, a passkey also answers the second step.
Adding only a passkey leaves password sign-in unchanged, because turning it off would
break apps that can send nothing but a password.

## Which sign-ins it covers

**Only a local-password sign-in asks for the second step.** The check sits in
`Service.loginWithProvider`, inside the transaction that holds the account row lock and
opens the session, so turning two-step on cannot race a sign-in past it. OAuth, LDAP,
network, device, app-key, refresh and demo sign-ins do not ask: an outside provider
applies its own policy, and the device and app-key flows are approved from a session
that already passed.

**Password-only apps are refused, not let through.** Jellyfin and Audiobookshelf
clients cannot answer a second step, so their password sign-in fails for an account
with two-step on, as it does for one that must change its password. Letting them
through would make the second step optional for anyone holding the password.

**Passkey sign-in follows the password policy.** It checks that the account is enabled,
that local sign-in is allowed for it, and the server's local-password policy, under the
same locks. A server that has moved to single sign-on is not reopened by a passkey.

**A reset or an invitation signs in through the second step too.** The password change
commits; the sign-in that follows is refused, and the client sends the person to the
sign-in page. Resetting a password does not remove factors, since that would let an
email inbox stand in for both.

## Challenges

**One row per attempt, stored as a digest.** `auth_second_factor_challenges` holds the
SHA-256 of a random token, the purpose, the account when known, the WebAuthn session
data and an expiry five minutes ahead on the database's clock. Any API process can
finish an attempt another began. Success deletes the row, and so does the fifth wrong
answer.

**A challenge is bound to the password that earned it.** The row keeps a digest of the
password hash. Completion compares it with the locked account, so a password changed
between the steps ends the attempt.

**The password step alone earns no trust.** It leaves the sign-in budget spent and the
address unknown. Completing the second step trusts the address, as a finished password
sign-in does.

## Codes

**An authenticator code works once.** Codes are RFC 6238 with SHA-1, six digits and 30
seconds, the only settings every authenticator app supports. One step either side is
accepted for clock drift. The row records the last step used, and an equal or older
step is refused.

**Guesses are limited per account, across challenges.** Someone with the password can
open new challenges at will, so a per-challenge limit is not enough. After 10 wrong
codes in a row the authenticator locks for 15 minutes, doubling with each further wrong
code up to a day. A correct code resets the count. Recovery codes and passkeys still
work while it is locked, so an attacker cannot lock the holder out.

**Recovery codes carry 80 random bits, and are stored as SHA-256.** That is too much to
guess, so a fast digest is enough. Each works once. Making a new set replaces the old.

**The secret is encrypted at rest** with `internal/secret`, bound to its table, column
and account, so a copied row does not decrypt for another account.

## Passkeys

**The relying party comes from `server.public_url`.** WebAuthn binds a passkey to a
host name, so the server never derives it from a request header. Passkeys need https,
or `localhost`, and a name instead of an IP address; otherwise the capability reports
them unavailable and only the authenticator app is offered.

**Each passkey records the host it was made for.** After the public host changes, older
passkeys cannot work. They stay listed as unusable, so the holder can see why and
remove them.

**A signature counter that goes backwards refuses the sign-in.** It suggests a cloned
authenticator. Synced passkeys report zero and are not affected.

## Changing factors and getting back in

**Every change asks for the password again,** so an unattended session cannot weaken or
take over an account. Renaming a passkey is the exception: it changes nothing about who can
sign in, so it needs no password and is not audited. Every other change is recorded in the
audit log without secrets.

There are three ways back in for someone who has lost their factors:

1. A recovery code.
2. An administrator's reset, which removes the app, recovery codes and passkeys, and
   signs the account out. Any administrator may reset an ordinary account; only the server
   Owner may reset an administrator's or their own.
3. `prairie auth` recovery on the server, for any account it names. Setting a temporary
   password clears the factors with the password it replaces. This is the Owner's way back:
   no administrator is above them.

Break-glass accounts can enrol. They are the most valuable accounts on the server, and
the recovery command already covers them being locked out.

**Promotion to administrator removes passkeys and pending challenges, and keeps the
authenticator app.** Someone else may have added a passkey while the account was ordinary, and
it would sign them in as an administrator. The app only ever adds a check to the password, so
keeping it cannot let anyone in (see [app keys](app-keys.md#promotion)).

**Factors stay with the server.** Authenticator secrets are encrypted with the server's key,
and a passkey works only at the address it was made for. A full restore onto the same server
keeps the live rows and never brings back the backup's, so a passkey removed since stays
removed and a spent recovery code stays spent. An account restored onto another server signs
in with its password alone until its owner sets the factors up again. See
[backups](backups.md).
