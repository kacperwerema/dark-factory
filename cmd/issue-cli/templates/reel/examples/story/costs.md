# Costs: <reel name> · <date>, round <n>

Keep one sheet beside each reel and add a line per paid step as it happens: the owner sees what a reel costs, and the month's caps stay in sight. The connectors' spend log (`issue-cli connectors <dept>`) is the source; a cost the meter can't read (a credit balance read by hand) says so.

| Item | Used | Share of the plan | Cost |
|---|---|---|---|
| Kling (credits), <n> per clip (<model>, <resolution>, <seconds> s, <format>, no sound) | <credits>: <n> clips made, <n> used (<clip ids>); rejected: <clip id> (<why>) | <credits> / <plan credits> = <%> | <money> |
| ElevenLabs: narration (<placement>) | <characters> billed (<characters> sent, <n> files, <seconds> s) | <characters> / <plan characters> = <%> | <money> |
| ElevenLabs: music (<seconds> s, instrumental) | <characters> | <characters> / <plan characters> = <%> | <money> |
| Agent sessions (issue-cli spend <dept>) | <tokens> | n/a | <money> |
| Agent time | <minutes> | | |
| Human steps | <who did what by hand, e.g. a cost entered by hand, a voice picked> | | |
| **Total** | | | **<money>** |

**Left this month:** Kling <credits> / <cap> · ElevenLabs <characters> / <cap>.

**Forecast:** <what is still to pay for this reel: a re-render from the same files costs nothing; a new clip costs <n> credits>.

**Assumptions:** <plan prices and exchange rates the money column uses>.

## Round <n> (<date>)
- <tool>: <what was made, its cost, the counter after it>
