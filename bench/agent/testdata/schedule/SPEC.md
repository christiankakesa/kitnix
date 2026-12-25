# Schedules

Package `schedule` has one function:

```go
// Next returns the first run of a schedule that is later than after.
func Next(schedule string, after time.Time) (time.Time, error)
```

A schedule is a line of text:

```
every <interval> [from <time> to <time>] [on <days>] [except <dates>]
```

Examples:

```
every 15m
every 2h from 09:30 to 17:00
every 90m from 08:00 to 12:30 on mon-fri except 2026-12-25,2027-01-01
every 1h on sat,sun
```

## Parts

- **interval:** a whole number without a sign, followed by `m` (minutes) or `h`
  (hours). From 1 minute to 24 hours.
- **from, to:** times of the day as `HH:MM`, from `00:00` to `23:59`, always with
  two digits each. `from` can be the same as `to`, but not later. Without this
  part, it is `from 00:00 to 23:59`.
- **days:** a list with commas of `mon`, `tue`, `wed`, `thu`, `fri`, `sat`, `sun` and
  of ranges such as `mon-fri`. A range can go over the end of the week: `sat-mon`
  is Saturday, Sunday and Monday. A range from a day to itself is that day. A day
  can be named more than once. Without this part, it is all days.
- **dates:** a list with commas of dates as `YYYY-MM-DD`. There are no runs on
  them. They must exist: `2026-02-30` is an error.

The parts are in this order, each at most once, with one or more spaces between
the words. Spaces before and after the line do not matter. All is in lower case.
Lists have no spaces in them and no empty elements.

## Runs

- On each day that counts, the first run is at `from`. The next ones follow at the
  interval, as long as they are not later than `to`. A run at `to` itself counts.
- Each day starts again at `from`: `every 5h` runs at 00:00, 05:00, 10:00, 15:00 and
  20:00 on every day.
- Runs are at full minutes, with zero seconds.
- All times are in UTC, and so is the result. `after` can be in any time zone.
- The result is always later than `after`, never the same.

Anything else is an error, and the time returned with it is the zero `time.Time`.
