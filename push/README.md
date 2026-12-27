# push

Sends notifications to Android and iOS through Firebase Cloud Messaging. Nothing here knows
about Coach, so it can be copied to another Go app with a Postgres database. The matching app
side is the `push` module in the Coach app's repository. The two belong together: on Android that
module builds the notification from what this one sends.

## What it takes care of

- **Nothing lost, nothing false.** `Enqueue` writes to an outbox table in your transaction. If the
  change rolls back, so does the notification. If the server crashes, the next start sends it.
- **Retries** per device, with growing waits, as long as FCM asks for, until the message expires.
  A crash at the wrong moment can send one twice; with a `CollapseKey` the second replaces the first.
- **The right person.** A device belongs to whoever registered on it last. Messages queued for the
  previous person are dropped.
- **Clean-up.** Devices that uninstalled the app are forgotten when FCM says so.
- **No polling.** With nothing to send it leaves the database alone, so a serverless one can sleep.

## Add it to an app

1. Copy this folder and `db/migrations/000016_push.*.sql`. It needs `pgx/v5` and
   `golang.org/x/oauth2`. The tests use `dbtest.New`, which returns a migrated, empty database;
   swap in your own.
2. Create it, and run the sender next to the HTTP server:

   ```go
   sender, err := push.NewFCM(serviceAccountJSON) // a nil Sender turns push off
   service := push.New(pool, sender, slog.Default())
   go service.Run(ctx) // wait for it to return before closing the pool
   server.Handler = service.Middleware(router)
   ```
3. Add an endpoint for signed-in users that calls `service.Register(ctx, userID, deviceID)`.
4. Notify someone, inside the transaction that makes the change:

   ```go
   err := service.Enqueue(ctx, tx, userID, push.Message{
       Title: "Asha", Body: "See you at 5",
       CollapseKey: "chat-42",
       Data: map[string]string{"screen": "chat", "id": "42"},
   })
   ```

   `Unschedule` takes back a notification that the app scheduled on the phone itself. A message with
   only that shows nothing.

   Outside an HTTP request, call `service.Wake()` after committing.

`Sender` is an interface, for tests or for another service than FCM.
