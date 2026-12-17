# How Sutra works

A customer pays for an order. A manager has to approve it. Three days later it ships. Somewhere in those three days you will deploy, a server will restart, and something will crash.

This page shows what Sutra does about that. It takes about five minutes, and you do not need to install anything. Reading on GitHub? The [website version](https://debrajrout.github.io/sutra/guides/how-sutra-works/) has demos you can click.

## The problem

Here is the order as plain Go:

```go
receipt := charge(order)
waitForApproval(order)
time.Sleep(3 * 24 * time.Hour)
ship(order)
```

It reads well, and it cannot work. If the process stops during the sleep, the program forgets everything. Run it again and you charge the customer twice.

So teams add a status column, a job that looks for stuck orders, a retry table and a lock. The four lines are still in there somewhere, spread over five files.

Sutra lets you keep the four lines. It saves the result of each step, so the function can continue after any stop.

## Try to break it

This is the same order, written with Sutra. Start it, then kill the worker while a step is running.

<!-- demo: order -->

Three things to notice:

1. **A finished step stays finished.** Charge has a saved result, so a new worker does not charge again.
2. **Waiting is free.** While the order waits for a person or a timer, no worker is busy with it.
3. **A step that was cut off runs again.** Sutra cannot know whether the card was charged just before the crash. That is why each activity gets an [idempotency key](../concepts/activities.md#idempotency): a fixed ID you send to the payment provider, so it can ignore a duplicate.

## The four parts

| Part | What it does | Who runs it |
| --- | --- | --- |
| **Workflow** | A Go function that decides what happens next. `OrderWorkflow` is one. | Your worker |
| **Activity** | A Go function that does real work, such as calling a payment provider. `Charge` and `Ship` are two. | Your worker |
| **Worker** | Your program. It asks Sutra for work and runs your functions. | You |
| **Sutra server** | Saves every step in PostgreSQL and hands out work. It never runs your code. | You, as one binary |

Your own API only talks to the Sutra server. It can start an order, send an approval and ask how far an order is.

## How a new worker knows where to continue

It does something simple: it runs your function again from the top. Every finished step returns its saved result at once, so the function quickly reaches the first step that is not finished. This is called **replay**.

<!-- demo: replay -->

Replay explains the one big rule of workflow code: **it must take the same steps every time it runs.** If it looked at the real clock or picked a random number, the second run could take a different path from the first.

| In a workflow, do not use | Use |
| --- | --- |
| `time.Now()` | `sutra.Now(ctx)` |
| `time.Sleep(d)` | `sutra.Sleep(ctx, d)` |
| `uuid.New()` or `rand` | `sutra.NewUUID(ctx)` |
| An HTTP or database call | An activity |

Activities have no such rule. They are ordinary Go and can do anything.

## Why two workers never finish the same task

A worker that takes a task gets a **lease**: a claim that ends unless the worker keeps renewing it. If the worker freezes, the claim ends and another worker takes over. The tricky case is when the first one wakes up again.

<!-- demo: lease -->

## What Sutra promises

| Thing | Promise |
| --- | --- |
| A saved step | Never lost while your PostgreSQL data is safe, and never run again during replay |
| An activity | Runs **at least** once. A crash at the wrong moment can run it twice, so make it safe to repeat. |
| A signal | Kept until the workflow reads it, in order, and delivered once |
| A timer | Fires at its time or later, never earlier. If everything was down, it fires when Sutra is back. |
| A late worker | Its result is refused |

Sutra keeps its state in PostgreSQL, so workflows pause while the database is down. Production needs a [highly available database](self-hosting.md#production-database).

## Next

- [Run it in five minutes](getting-started.md) with Docker. You do not need Go.
- [Build the order app](tutorial.md) yourself, and crash it for real.
- [Look up a word](../glossary.md) you do not know.
