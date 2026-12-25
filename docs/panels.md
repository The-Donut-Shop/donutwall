# Your own panels

A panel is one JavaScript file. Put it into `config/panels/`, for example `config/panels/load.js`, and name it in
`config/hub.json`:

```json
{ "panels": [["cpu"], ["storage"], ["network"], ["internet", "load"]] }
```

The wall shows it within seconds, and follows every time you save the file. A file with the name of a
[built-in panel](../web/panels) replaces that one. If your panel has a mistake, only your panel is affected; the browser's
console (F12) says what is wrong.

## An example

```js
import { lines, niceMax, peak } from '../charts.js';

export default {
  title: 'Processors',
  blocks: [
    {
      size: 'rows', caption: 'Right now', columns: ['Load', 'Clock'],
      row: m => [m.load?.toFixed(2), m.mhz && `${(m.mhz / 1000).toFixed(1)} GHz`],
    },
    {
      size: 'chart', caption: 'Temperature, last 15 minutes',
      canvas(el, x) {
        const all = x.recent('temp');
        lines(el, all, { min: 20, max: niceMax(peak(all), [60, 80, 100]), unit: '°' });
      },
    },
    {
      size: 'rest', caption: 'Off right now', markup: '<p></p>',
      draw(el, x) { el.firstChild.textContent = x.machines.filter(m => !m.online).map(m => m.name).join(', ') || 'none'; },
    },
  ],
};
```

## A panel

| | |
|---|---|
| `title` | text at the top |
| `blocks` | what is in it, from top to bottom |
| `note` | optional, top right: a text, `{ text, tone: 'late' }` (amber) or `'bad'` (red), or a list of machines for a legend |
| `use` | optional: `m => m.gpu` leaves out the machines that have nothing to show here |
| `height` | optional, in px: how high it wants to be when it shares a column |
| `stacked` | optional: other blocks for that case |

`title`, `note` and `caption` can also be functions of [x](#x) that return the value.

## A block

| | |
|---|---|
| `size` | `'rows'`: one line per machine. `'chart'`: a chart over time. `'rest'`: what is left. Or a number of px |
| `caption` | text above it; a list puts the first text on the left and the others over their columns |
| `prio` | which block stays when there is not enough room for all; 1 is the most important |

and one of these:

| | |
|---|---|
| `columns`, `row` | a table: the captions of the columns, and `(m, x) => [...]` with their values for one machine. What is `null` becomes a dash |
| `canvas` | `(canvas, x) => {}` draws a chart, once a second |
| `markup`, `draw` | your own HTML, and `(element, x) => {}` that fills it, once a second |

A column is 496 px high. With up to six machines a panel that has the column to itself shows its first three blocks, and
`rows`, `chart` and `rest` have the same height in all panels, so that everything stands in line. From seven machines on
the lines need so much room that only one other block fits beside them. Where two panels share a column, each shows its most
important block, and more if there is room.

**Set names as text, not as HTML.** Machines, disks and containers can have any name. Use `textContent`, or the helpers in
[`dom.js`](../web/dom.js): `text`, `tag` (a machine's colour and name), `list` (keeps a number of lines) and `css`.

## x

What every function gets:

| | |
|---|---|
| `machines` | the machines this panel uses, in the order of the wall |
| `state` | everything the hub knows at this moment, see below |
| `wall` | `title`, `tz` and `limits`: those under `alerts` in `hub.json`, but `boot` in seconds |
| `recent(key)` | the last 15 minutes of all machines as lines for a chart |
| `day(key)` | the same for the last 24 hours |
| `feed.recent(id, key)`, `feed.day(id, key)` | the raw numbers: 900 values, one per second, and 1440, one per minute, oldest first. `NaN` = no data |
| `row`, `who` | height of a machine's line and width for its name, in px, for charts with one line per machine |
| `recorded(key)` | words like "Recording since Tue 14:00" while there is little to see in 24 hours yet; `note: x.recorded('temp')` for `strips` |
| `marks`, `wholeDay` | labels for a time axis of 24 hours. Without them a chart says "15 min ago". For `lines`: `lines(el, x.day('temp'), { min: 20, max: 100, unit: '°', marks: x.wholeDay })`, and `marks: x.marks` for `strips` |

`key` is one of `cpu`, `mem`, `gpu`, `temp`, `rx`, `tx`, `rd`, `wr`, `busy`.

A machine `m` has the fields of the [message](collectors.md#the-message) and what the hub adds: `name`, `short`, `color`,
`alt` (the colour is used twice), `online`, `lastSeen`, and in `net` the bytes since midnight, `rxDay` and `txDay`. While
a machine is off, its last numbers stay. Of its containers you get the 30 that use the most memory; the counts are complete.

`state` has `now` (milliseconds), `m` (all machines by id), `order`, `alerts` (`level`, `id`, `text`) and `wan`: `up`, `rtt`,
`jitter`, `loss`, `router` in ms and percent, and `hist` with the pings of the last hour, or `null` if the internet is not
watched. Have a look at `http://<hub>:8110/api/state`.

## Charts

[`charts.js`](../web/charts.js) has `lines`, `strips` (one small line per machine), `flow` (up and down), `histogram` and
`ring`, and helpers for round scales. The [built-in panels](../web/panels) are short and use all of them.

A panel may load data from other servers with `fetch`, if they allow it, and show their pictures. Do that every few minutes,
not in every `draw`, and not with `await` at the top of the file: the panel would appear only when the answer is there.
Programs run only from the wall itself: put a library into `config/panels/` and import it from there. Frames and videos from
other servers stay empty.

**No animations.** `transition` and moving things made this page need 73% of a processor core on a small server, instead
of 6%. Once a second is enough.

## Working on it

`node tools/serve.js` shows the page with made-up machines, without a hub: <http://127.0.0.1:8977/?mock>. `?mock=8` has eight
of them, and [`mock.js`](../web/mock.js) lists the other switches. `&panels=cpu,load|network` tries out an arrangement.
