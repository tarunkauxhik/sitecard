import { describe, expect, it } from "vitest";
import type { Finding } from "./api";
import { evidenceText, groupFindings, groupTechFindings } from "./findings";

const f = (id: string, severity: string): Finding => ({ id, severity, title: id }) as Finding;

describe("groupFindings", () => {
  it("orders groups critical, warning, info, pass and keeps api order inside a group", () => {
    const groups = groupFindings([f("p1", "pass"), f("w1", "warning"), f("c1", "critical"), f("w2", "warning"), f("i1", "info")]);
    expect(groups.map((g) => g.severity)).toEqual(["critical", "warning", "info", "pass"]);
    expect(groups[1].findings.map((x) => x.id)).toEqual(["w1", "w2"]);
  });

  it("drops empty groups", () => {
    expect(groupFindings([f("p1", "pass")]).map((g) => g.severity)).toEqual(["pass"]);
  });

  it("handles null and empty findings", () => {
    expect(groupFindings(null)).toEqual([]);
    expect(groupFindings([])).toEqual([]);
  });

  it("drops unknown severities", () => {
    expect(groupFindings([f("x", "fatal"), f("c1", "critical")]).flatMap((g) => g.findings.map((x) => x.id))).toEqual(["c1"]);
  });
});

describe("groupTechFindings", () => {
  it("groups tech by category, preserving titles and order within each category", () => {
    const next = { ...f("tech.nextjs", "info"), title: "Framework: Next.js" };
    const wp = { ...f("tech.wordpress", "info"), title: "CMS: WordPress (version shown)" };
    const express = { ...f("tech.express", "info"), title: "Framework: Express" };
    expect(groupTechFindings([next, wp, express])).toEqual([
      { category: "Framework", findings: [next, express] },
      { category: "CMS", findings: [wp] },
    ]);
  });

  it("keeps uncategorized findings visible and hides empty groups", () => {
    const none = { ...f("tech.none", "info"), title: "No technologies detected" };
    expect(groupTechFindings([none])).toEqual([{ category: "", findings: [none] }]);
    expect(groupTechFindings(null)).toEqual([]);
  });
});

describe("evidenceText", () => {
  it("returns strings unchanged, including markup", () => {
    expect(evidenceText("<script>alert(1)</script>")).toBe("<script>alert(1)</script>");
  });

  it("pretty-prints objects", () => {
    expect(evidenceText({ header: "x-frame-options" })).toBe('{\n  "header": "x-frame-options"\n}');
  });

  it("returns empty text for missing evidence", () => {
    expect(evidenceText(undefined)).toBe("");
    expect(evidenceText(null)).toBe("");
  });
});
