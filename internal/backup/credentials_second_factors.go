package backup

// Second factors (docs/architecture/second-factors.md) are carried like other
// long-lived credentials: a full restore keeps the live server's rows.

// totpFactorCarry carries authenticator apps with their recovery codes. One an
// administrator removed since the backup would lock its holder out again, and
// spent recovery codes would work again.
var totpFactorCarry = &carrySpec{
	key: columnUserID, same: []string{columnUserID, "secret_ciphertext"}, credential: everyRow,
	owners: []string{columnUserID}, owned: keyOwnerRestored,
	describe: `format('authenticator app (account %s)', r.user_id)`,
}

// passkeyCarry carries passkeys. A passkey signs in by itself, so one removed
// since the backup must stay removed.
var passkeyCarry = &carrySpec{
	key: "id", same: []string{"id", columnUserID, "credential_id"}, credential: everyRow,
	owners: []string{columnUserID}, owned: ownerCarried(columnUserID),
	describe: `format('passkey %s %L (account %s)', r.id, r.name, r.user_id)`,
}
