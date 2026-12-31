# Database connection pool

Each Prairie server talks to PostgreSQL through one pool,
`database.max_connections` wide: 20 by default, or `PRAIRIE_DB_MAX_CONNECTIONS` for
one server. `internal/database/postgres.go` holds its other defaults.

A connection costs PostgreSQL 15 to 25 MB of private memory once it has served
requests. About half is PostgreSQL's cache of the tables and indexes the
connection has used, a third the statements prepared on it. Every connection
builds both for itself, so a request on a new connection is slower than one on a
warm connection.

The spare connections of a burst close one to two minutes after it, also while
other requests keep coming. That needs a health check no more often than the
idle limit: pgxpool hands out the most recently used connection first, but each
check puts the idle ones back in reverse, so a spare one is used next and its
idle time starts over. An operator who sets `pool_max_conn_idle_time` in
`DATABASE_URL` should set `pool_health_check_period` to at least the same.
Bursts more than two minutes apart open their connections again each time.

A narrower pool saves memory while a server is busy. It is slower during a
library scan and whenever the disk stalls, because a request that writes holds
its connection until PostgreSQL has synced each commit and others queue behind
it. It also leaves less room for the locks below.

## Work that holds a connection and needs another

Some work holds a lock on one connection while it queries through others. If
such work ever holds every connection, each holder waits for another to finish
and the whole server stops answering until it is restarted. So:

- Bound how many can hold a connection at once, to at most a quarter of the
  pool and no more than four. `localSidecarLockSlots` in `internal/metadata` is
  the pattern. Local artwork, chapter thumbnail, episode order and webhook item
  locks each do this. Playback's session locks may take half of the pool, eight
  at most, for the length of one request.
- These limits are per kind of lock. Together they can still add up to the whole
  pool, even at the default 20, so add a kind only when nothing else works.
- A task that runs once at a time may hold one through `pglock.TryAcquire`.
- Work that holds a lock for minutes takes a session outside the pool with
  `pglock.TryAcquireSession`, which costs one more connection while it runs.
- The per-user download quota lock (`internal/downloads/quota_lock.go`) is held
  for milliseconds, but many users can start at once and the work under it runs
  through several repositories. It takes a session outside the pool as well,
  with the limit above on how many are open: a server can use up to four
  connections beyond `database.max_connections` for it. Each start pays for a
  new connection, about 2 ms with a local PostgreSQL. Starts beyond the limit
  wait in memory.
- Pass the transaction or connection you already hold to the code you call.
  Asking the pool again from inside a transaction has the same problem.
- Open rows hold their connection too. Read them into a slice and close them
  before the next query, then load what belongs to them with one query for all
  their ids. `make verify-query-loops` fails in CI on a query inside a
  `rows.Next()` loop, also when it is several calls away, and prints the calls
  that lead to it.

## One query per item

A list of 200 items that reads each item's files on its own sends 200 queries.
Read them with one query for all the ids and look each item up in the result.

A repository method that reads one item, and has a sibling that reads many,
names the sibling in its doc comment:

```go
// GetByID returns one item.
//
//prairie:batch GetByIDs
func (r *ItemRepository) GetByID(ctx context.Context, id string) (*models.MediaItem, error)
```

`make verify-query-loops` then fails in CI on a call to it, directly or through
an interface, inside a loop that passes it a value of that loop. Retrying the
same value in a loop is fine. So is a function that also calls the batch method,
because its loop is the fallback for a reader that has no batch method.

The check only knows about marked methods. When you add a batch method, mark
the single one, and mark helpers that wrap it once they have a batch version.
For settings, `settingread.Many` reads several keys from any settings reader.

Writes have the same cost: one `tx.Exec` per item is one round trip per item,
with the transaction and its locks held open all the while. Queue the statements
on a `dbbatch.Batch` and send them together:

```go
var batch dbbatch.Batch
for _, id := range ids {
	batch.Queue(`INSERT INTO t (id) VALUES ($1)`, id)
}
return batch.Exec(ctx, tx)
```

They run in the same order on the same transaction, and `Exec` returns the first
error. Use `Statement.OnError` for an error message that names the item.
`make verify-query-loops` reports a `range` loop over a slice or map that a
batch can replace as it is. If the loop also does other work per item, such as
sending an event, do that after the batch has run. It leaves out loops that read each result, build the SQL per item or make
another query, because those need a different fix, such as one statement with
`unnest` or `RETURNING`.

One statement that updates many rows locks them in whatever order it finds them.
If another transaction can write several of the same rows, lock them first in an
agreed order, with `SELECT ... ORDER BY ... FOR NO KEY UPDATE` in a CTE. Otherwise
the two can deadlock.
