# Sitecard design

## The inspection card

Sitecard issues a grade for a website on a date and shows the findings behind it. A large letter in
a framed placard leads the report. Give it the directness of a posted inspection grade, with an
original layout and Sitecard’s own wording. Put the next action close to the result and let readers
trace each recommendation to its finding and evidence.

This specification covers the landing page, scan reports, architecture page, and their shared UI.
The scan form is available without signup.

## Color and type

| Role | Light | Dark |
| --- | --- | --- |
| Paper | `#F6F7F5` | `#121B2D` |
| Surface | `#FFFFFF` | `#1D2A3F` |
| Ink | `#172033` | `#F2F5FA` |
| Muted ink | `#4A5568` | `#B8C5D8` |
| Rule | `#D9DDE3` | `#35445C` |
| Action ink-blue | `#24479B` | `#9AB7FF` |
| Text on a filled action button | `#FFFFFF` | `#121B2D` |
| Critical | `#B42318` | `#FF9A90` |
| Warning | `#9A5B00` | `#F7C477` |
| Info | `#3F5F86` | `#A9C8F0` |
| Pass | `#2F6F4E` | `#95D6B0` |

Dark mode follows the system preference and uses deep navy paper with lighter raised surfaces.
Use the action color on the primary button and underlined links.
Secondary buttons use neutral ink. Use a single depth treatment per element. The placard gets a
2px frame on the page paper and an 8px radius. The frame uses the grade’s ink or muted ink while
unissued. Use a 6px radius on inputs and buttons. Fill the primary button and outline the input
on the page paper. Finding rows are square and separated
by spacing. A lightness change can set evidence or a notice apart without adding an outline or
shadow.

All supplied light hex values pass in their assigned roles and are retained. The dark palette and
button foregrounds are new. Use muted ink for a control boundary and ink for its 2px focus outline,
offset from the control so it contrasts against the surrounding paper or surface. The rule token is
for optional decorative dividers. Each ratio below uses the lower result across paper and surface
where both are applicable. Normal text needs 4.5:1. Meaningful graphics and control boundaries
need 3:1. [WCAG 2.2 contrast minimum](https://www.w3.org/TR/WCAG22/#contrast-minimum),
[W3C non-text contrast guidance](https://www.w3.org/WAI/WCAG22/Understanding/non-text-contrast.html).

| Pair | Light | Dark |
| --- | ---: | ---: |
| Ink on paper or surface, including focus outlines | 15.14:1 | 13.21:1 |
| Muted ink on paper or surface, including input outlines | 7.00:1 | 8.26:1 |
| Action ink-blue on paper or surface | 7.98:1 | 7.28:1 |
| Button text on action fill | 8.57:1 | 8.68:1 |
| Critical on paper or surface | 6.12:1 | 7.06:1 |
| Warning on paper or surface | 5.05:1 | 9.01:1 |
| Info on paper or surface | 6.12:1 | 8.39:1 |
| Pass on paper or surface | 5.58:1 | 8.61:1 |

Every severity has a text label beside a distinct drawn glyph. Use an octagon for Critical, a
triangle for Warning, a circle for Info, and a check mark for Pass. Hide the redundant glyph from
assistive technology. Grade letters A and B use pass ink, C uses warning ink, and D and F use
critical ink. Read the letter with its label, for example “Grade C.”

Self-host Public Sans at weights 400, 600, and 800 through `next/font`. Use 400 for body, 600 for
controls and smaller headings, and 800 for the hero and grade. Use IBM Plex Mono through
`next/font` for evidence and code values such as literal header values and software versions.
Set hosts, grades, scores, dates, counts, and UI labels in Public Sans. Use tabular figures
where numbers change in place.

Base the type scale on 16px with a factor of 1.2. Use about 13.33px for secondary metadata, 19.2px
for small headings, 23.04px for section headings, 33.18px for the mobile hero, and 39.81px for the
wide hero. Use 57.33px for the grade on narrow screens and 82.56px where it fits. Give headings
slight negative tracking (around `-0.02em`) and body text a line height of 1.5. Set body measures
between 50 and 75 characters where space permits and cap the hero heading at about 30 characters
per line. Let narrow screens wrap naturally.

## Landing page

Wide layout. Bracketed report values indicate where data from a public scan goes.

```text
Sitecard                                                               GitHub

A grade for any website,                 Sample report
with the fixes behind it.                +------------------------------+
                                         | [Grade]   Site grade         |
Checks security headers, SSL and DNS,    |           [Score] / 100      |
the software a site runs on,            |           [Host]             |
and page speed.                         |           Issued [date]      |
                                         |           Report [ID]        |
Website address                          +------------------------------+
[example.com             ] [Scan site]   [Severity + finding 1]
Try example.com or github.com            [Severity + finding 2]
                                         [Severity + finding 3]

What it checks
  Security headers     [Finding and one line of evidence]
                       [What this means for the site]
  SSL & DNS            [Finding and one line of evidence]
  Tech stack           [Finding and one line of evidence]
  Performance          [Finding and one line of evidence]
                       [Screenshot from the browser run]

How a scan works
  1. Submit a public website address.
  2. Sitecard sends the checks to workers through Kafka.
  3. Sitecard combines the results and issues a grade when it has enough data.
  4. AI writes fixes from the findings when available. Otherwise, Sitecard uses standard fixes.

[Privacy line]
GitHub
```

Single-column layout.

```text
Sitecard              GitHub

A grade for any website,
with the fixes behind it.
[Detail sentence]

Website address
[example.com              ]
Try example.com or github.com
[Scan site                ]

Sample report
+--------------------------+
| [Grade]    [Score] / 100  |
|            [Host]         |
|            Issued [date]  |
|            Report [ID]    |
+--------------------------+
[Finding 1]
[Finding 2]
[Finding 3]

What it checks
[Checks and their examples]

How a scan works
[Steps 1 through 4]

[Privacy line]
GitHub
```

The header, hero, checks, scan steps, and footer share a 72rem container and the same gutters.
Use a left-aligned, approximately 7:5 split where both columns fit (start at 56rem). The featured
Security headers panel spans the full content grid. Keep the form before the sample in reading
order. At narrow widths, stack the button under the input group and the sample below the form.

The two example hosts are buttons that fill the input and return focus to it. Place the examples
8–12px below the field. Show an error between the input and examples only when present, and
associate it with the input. The user chooses “Scan site” to submit. Keep the label visible and
accept a bare hostname or a full public URL. Show “Scanning…” during submission.

Put “How it works” and “GitHub” on the right of the header.

The sample comes from a completed local Sitecard scan of the public host `example.com`. Report
`ce44cc3f-6234-497b-a753-165104c0bf2c` finished on 9 December 2026 (UTC) and returned a C (70/100),
with a Lighthouse performance score of 100/100. Use the captured host, issue date, stored grade
and score, coverage note when needed, and three actual findings. Prefer
Critical, then Warning, then Info, then Pass, in report order within each severity. Choose another
real public scan if the first has fewer than three displayable findings. Render a small snapshot
in a server component, with no live request or screenshot in the hero.

“What it checks” is a list with Security headers given more room for its explanation. Give each
check one actual result and a short explanation of what it shows. Draw from the featured scan
where possible and record another real source where a result is missing. Include a screenshot from
the browser run in a simple phone-width frame in the Performance row and name its source host.
The sample card records the date. Keep each check’s title and example distinct through content and
hierarchy. The landing list stays readable without JavaScript.

Use the privacy line “We store the website address without its query string and the scan results,
including screenshots when captured. We don’t sell your data.” Link “GitHub” to the Sitecard
repository in the footer.

## Scan report

Wide layout with a left severity count rail inside each check section.

```text
Sitecard                                         Scan another site

+---------------------------------------------------------------+
| [Letter grade]   Site grade                                   |
|                  [Score] / 100                                |
|                  Based on 2 of 3 scored checks [when needed]  |
|                  [Host]                                       |
|                  Issued [date]                                |
|                  Report [ID]                                  |
+---------------------------------------------------------------+
[Copy link]
All checks finished: 4 warnings in Security headers, 2 in SSL & DNS.
Cached report from 9 minutes ago.  [Scan again]
[Bot-protection notice]

Fix these first
[AI-generated, check before applying / Standard recommendations]
  1. [Fix title, why it matters, how to fix it]   View finding
  2. [Next fix]

Security headers                                      [Check score]
[Severity counts]     [Glyph] [Severity] [Finding title]
                      [Plain-text evidence in a mono block]
                      [Show N passing findings]

[SSL & DNS, Tech stack, Performance, Screenshot as applicable]
```

Single-column layout while running and after issuance.

```text
While queued or running       Done or partial

Scan another site             Scan another site
+-----------------------+     +-----------------------+
| Grading...            |     | [Grade] [Score] / 100  |
| [Host]                |     | [Scored-check note]    |
+-----------------------+     | [Host]                |
Scanning... 1 of 3 checks      | Issued [date]         |
returned.                     | Report [ID]           |
                              +-----------------------+
                              [Copy link]
Inspection checklist          [Status and notices]
[Tick] Security headers
       Finished
[Ring] SSL & DNS              Fix these first
       Waiting for result     [Source and numbered fixes]
[Ring] Tech stack
       Waiting for result     Security headers
                              [Severity counts]
[Arrived findings]            [Glyph] [Label] [Title]
                              [Evidence]
                              [Show N passing findings]
```

Derive the displayed hostname from the stored URL. Use `completed_at` for the issue date and show
“Report [first eight characters of scan_id]” below it in Public Sans with tabular figures, including
on the sample. Leave the issue fields empty while work is pending. Preserve stored grade and score
versions, grade caps, and display rounding. Combine progress and the findings that drove the
grade in one status line. Count the available scored results against the scored checks this scan
expected. Tech stack and Screenshot
don’t contribute. A fast-only scan with both available scores is complete for scoring. Keep the
existing fallback for older reports that omit expected checks. “Based on 2 of 3 scored checks”
is the pattern for a grade with missing scores.

Put “Fix these first” below the placard and any notices. Use an ordered list in the reporter’s
ranked order, with each fix linking to its finding. Show “AI-generated, check before applying”
or “Standard recommendations” using the report’s source. When there are no critical findings,
lead the summary with the first ranked fix, including when templates fill the gaps. Keep the
recommendation summary, effort, and instructions as text. Check sections follow the scan’s
expected order, with any other received sections after them. Show the actual count for each severity, then finding rows with a
glyph, label, title, and evidence below the title when present. Keep technology categories where
available. Collapse passing findings per check behind “Show N passing findings.” Put counts above
the rows on narrow screens. Show a validated screenshot in its own check section.

Keep the placard free of controls. Put “Copy link” in a separate row immediately below it. Copy the
same-origin absolute URL for `/scan/[id]` without transient cache or cooldown flags. Keep focus on
the button and announce “Link copied.” in a polite live region after success. Clear the message
after two seconds. If the clipboard fails, show “Couldn’t copy the link. Copy it from this field.”
with a labeled, selectable URL field. Keep both
the copied URL and its fallback independent of the scanned site’s address.

### Report states

| State | Display and next action |
| --- | --- |
| Loading | “Loading report…” in the report header. Wait for scan data before showing a host or expected checks. |
| Queued | “Queued. Waiting for a worker.” Show “Grading…” in the placard and “Waiting for result” for outstanding expected checks. Show a queue position only if the API supplies it. |
| Running | “Scanning…” and the number of expected checks returned, with “Grading…” in the placard. Tick each successful check on arrival, show its available results below, and leave outstanding checks marked “Waiting for result.” Use a separate mark and text for a returned failure, timeout, or block. |
| Done | Show the issued placard and combine “All checks finished” with the findings that drove the grade. Explain when the available results don’t support a grade. |
| Partial | “Some checks couldn’t finish” with a summary of the findings that contributed or the reason a grade is unavailable. Keep results and any issued grade, identify each missing check, and offer “Scan again”. |
| Failed | “No checks finished successfully. Scan again to retry.” Show an unissued placard with “Grade unavailable”, keep any returned check errors visible, and offer “Scan again”. |
| Cached | Show “Cached report from [age].” as muted text beside a text-style “Scan again” button. During a retry use “Scanning…”. If the API denies a fresh scan, keep this report and show the existing cooldown. |
| Bot protection | “Bot protection blocked [affected checks]. Those results may describe the protection page.” Include a vendor name when reported, and say which scores were excluded. Keep independent results visible. |
| AI pending | “Writing recommendations…” under “Fix these first”. Keep the grade and checks visible and follow the existing 45-second window after completion. |
| Not available | For a missing expected result after completion, show “Not available” in its check section. If no scores contribute, show “Grade unavailable” with the reason. If recommendations fail to arrive, show “Recommendations aren’t available. Review the findings below.” Display a returned standard list with its source label. |
| Not found | “We couldn’t find this report. Check the link or scan the site again.” Link to the scan form. |
| Network error | “Couldn’t load the report. Check your connection and try again.” Offer “Try again” for the same report and keep any received results visible. If live updates stop, say so and offer the same retry without submitting a new scan. |

The inspection checklist comes from `expected_checks`, with the existing compatibility fallback.
Browser checks appear when expected. When browser work is skipped, explain it separately and keep
the actual checklist and scoring denominator. Announce meaningful progress in one polite live
region without moving focus or rereading the report.

## Architecture, shared previews, and recovery pages

`/how-it-works` uses the same paper, typography, and left edge as the landing page. One diagram
traces a scan from the API and outbox through Kafka, workers, the aggregator, Postgres and Redis,
and the browser’s event stream. Follow it with short sections on SSRF, rate limits, caching, and
the AI reporter. Describe the reporter’s generic OpenAI-compatible endpoint.

Use a static Open Graph cover for the landing page and a request-time placard for the scan route.
The scan preview shows the stored grade, the displayed score, and the hostname. Give running and
unavailable reports a muted unissued state. Both covers use the light palette and local fonts from
[Public Sans v2.001](https://github.com/uswds/public-sans/releases/tag/v2.001).

The not-found and runtime-error pages use the shared shell and one recovery action each. Say what
happened in the heading. Offer “Scan a site” for a missing page and “Try again” for a runtime error.

## Motion and copy

Stamp the placard once when a live scan issues its grade. Use a 160ms scale from 0.96 to 1 and an
opacity change from 0.45 to 1. Reserve the grade area from the first render so the transform and the
new content stay in the same footprint. A sample, a report already issued when opened, and later
recommendation or connection updates all render without a stamp. With `prefers-reduced-motion`,
show the issued state immediately. Expand and collapse may respond to the user. All other updates
render without animation.

Use plain, specific, active language in sentence case. Use “Scan site”, “Scanning…”, and “Scan again”
through the scan flow. For an invalid address, show “Enter a public website address, like
example.com.” For a blocked address, show “Sitecard only scans public websites. Enter a public website
address.” If resolution fails, ask the user to check the spelling and try again. Show the API’s
retry time when supplied. If a failed submission could also be a rate limit, say “Couldn’t start
the scan. Wait a few seconds and try again.”

## Banned

- Inter, Geist, and Plus Jakarta.
- Purple, indigo, and violet.
- Gradients and blobs.
- Glassmorphism.
- Uniform big radius.
- Identical feature cards.
- A centered hero with one CTA below.
- All-caps eyebrow labels above headings.
- “→” on buttons or links.
- Middle-dot meta strings.
- Emoji and sparkle or AI icons.
- Invented stats or round numbers.
- Filler verbs or claims such as streamline, unlock, supercharge, empower, seamless, and effortless.
- Decorative hover effects on everything.
- Mono font for UI labels.

## Quality and acceptance

- Meet WCAG 2.2 AA in both themes. Support keyboard use and visible, unobscured focus, with
  44px minimum interactive targets for controls and standalone links. Wrap long hostnames,
  findings, and evidence and verify both pages at 320px without page-level horizontal scrolling.
- Reserve space for the placard states and media. Use a stable image aspect
  ratio, avoid font-driven reflow, and check for layout shift during loads and hydration.
  Keep the landing primarily server components and use client code for form interactions.
- Run Lighthouse on `/` from a local production build and report Performance, Accessibility,
  Best Practices, and SEO scores of at least 95 each. Keep initial landing JavaScript below
  150 KB and target LCP under 2 seconds.
- Preserve plain-text rendering of scanned and generated values. Preserve existing JPEG data URL
  validation and keep the current HTTPS documentation link allowlist and its URL restrictions.
  Keep the CSP unchanged. [Web rendering safeguards](SECURITY.md).
- Update web tests for queued, running, and terminal progress, checklist updates and missing checks,
  placard states including incomplete coverage and no grade, and copy-link success and fallback.
  Keep the existing safety tests passing and verify the two themes and reduced-motion behavior.
  Run `task test` and `task lint` with the Phase B implementation.
