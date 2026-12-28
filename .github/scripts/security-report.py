#!/usr/bin/env python3
"""Turns the report of one scanner into annotations and a job summary.

Both are visible from the run page without opening the log, which matters most
in repositories without code scanning. GitHub shows the first ten annotations
of each level and the whole summary; the log holds one line per finding.

Usage: security-report.py <secrets|misconfig|dependencies> <report>
       security-report.py govulncheck <report> <module directory> <exit status> <error log>

The module directory is the one govulncheck ran in; it only serves to point
the annotations at the right files. Its exit status tells whether the scan ran
to its end: the script fails the step when it did not, because a report that
was cut short would pass for a clean one. It also fails the step when the code
reaches a vulnerability.
"""

import json
import os
import sys
from collections import Counter

ROWS = 200
ERROR_LOG_LINES = 20
LEVEL = {"CRITICAL": "error", "HIGH": "warning"}
TITLE = {"secrets": "Secrets", "misconfig": "Misconfiguration", "dependencies": "Dependencies",
         "govulncheck": "Vulnerabilities the code reaches"}
# govulncheck exits with 0 after a scan in the JSON format, whatever it found,
# and with 3 after a scan in the text format that found a vulnerability.
COMPLETE = (0, 3)


def escape(text, is_property=False):
    text = str(text).replace("%", "%25").replace("\r", "%0D").replace("\n", "%0A")
    if is_property:
        text = text.replace(":", "%3A").replace(",", "%2C")
    return text


def cell(text):
    return str(text or "").replace("|", "\\|").replace("\n", " ")


def load(path):
    with open(path, encoding="utf-8") as source:
        return source.read()


def secrets(report):
    """Returns one row per finding of the gitleaks SARIF report."""
    report = json.loads(report)
    server = os.environ.get("GITHUB_SERVER_URL", "https://github.com")
    repository = os.environ.get("GITHUB_REPOSITORY", "")
    for result in (report.get("runs") or [{}])[0].get("results") or []:
        location = result["locations"][0]["physicalLocation"]
        file = location["artifactLocation"]["uri"]
        line = location["region"].get("startLine")
        fingerprints = result.get("partialFingerprints") or {}
        commit = fingerprints.get("commitSha", "")
        rule = result.get("ruleId", "")
        yield {"level": "error", "name": rule, "where": f"{file}:{line}", "file": file, "line": line,
               "detail": f"at commit {commit[:12]}, {fingerprints.get('date', '')[:10]}",
               "url": f"{server}/{repository}/commit/{commit}" if commit else None}


def misconfig(report):
    for result in json.loads(report).get("Results") or []:
        target = result.get("Target") or ""
        for finding in result.get("Misconfigurations") or []:
            if finding.get("Status") == "FAIL":
                line = (finding.get("CauseMetadata") or {}).get("StartLine")
                yield {"level": LEVEL.get(finding.get("Severity"), "warning"), "name": finding.get("ID"),
                       "where": f"{target}:{line or 0}", "file": target, "line": line,
                       "detail": finding.get("Title"), "url": finding.get("PrimaryURL")}


def dependencies(report):
    for result in json.loads(report).get("Results") or []:
        for finding in result.get("Vulnerabilities") or []:
            fixed = finding.get("FixedVersion") or "no fix released"
            yield {"level": LEVEL.get(finding.get("Severity"), "warning"), "name": finding.get("VulnerabilityID"),
                   "where": result.get("Target") or "", "file": None, "line": None,
                   "detail": f"{finding.get('PkgName')} {finding.get('InstalledVersion')}, fixed in {fixed}",
                   "url": finding.get("PrimaryURL")}


def govulncheck(stream, module_directory):
    """Returns one row per vulnerability with a call path into the scanned module.

    The report of govulncheck is a series of JSON objects: the advisories, then
    one finding per vulnerability and place it is used. A finding whose first
    frame names a function means the vulnerable function is called.
    """
    decoder, index, objects = json.JSONDecoder(), 0, []
    while index < len(stream):
        while index < len(stream) and stream[index].isspace():
            index += 1
        if index < len(stream):
            obj, index = decoder.raw_decode(stream, index)
            objects.append(obj)

    advisories = {obj["osv"]["id"]: obj["osv"] for obj in objects if "osv" in obj}
    used = {}
    for obj in objects:
        finding = obj.get("finding")
        if finding:
            entry = used.setdefault(finding["osv"], {"called": False, "frames": None, "fixed": ""})
            entry["called"] = entry["called"] or bool(finding["trace"][0].get("function"))
            entry["frames"] = entry["frames"] or finding["trace"]
            entry["fixed"] = entry["fixed"] or finding.get("fixed_version") or ""
    for identifier, entry in used.items():
        if not entry["called"]:
            continue
        advisory = advisories.get(identifier, {})
        frames = entry["frames"]
        vulnerable, call_site = frames[0], frames[-1]
        position = call_site.get("position") or {}
        yield {"level": "error", "name": identifier,
               "where": f"{vulnerable['module']}@{vulnerable['version']}",
               "file": os.path.normpath(os.path.join(module_directory, position.get("filename", ""))),
               "line": position.get("line"),
               "detail": f"{advisory.get('summary', '')}, fixed in {entry['fixed'] or 'no release'}",
               "url": (advisory.get("database_specific") or {}).get("url")}
    for identifier, entry in used.items():
        if not entry["called"]:
            yield {"level": "notice", "name": identifier,
                   "where": f"{entry['frames'][0]['module']}@{entry['frames'][0]['version']}",
                   "file": None, "line": None,
                   "detail": f"imported without a call to the vulnerable function, fixed in "
                             f"{entry['fixed'] or 'no release'}",
                   "url": (advisories.get(identifier, {}).get("database_specific") or {}).get("url")}


KINDS = {"secrets": secrets, "misconfig": misconfig, "dependencies": dependencies, "govulncheck": govulncheck}


def annotation(row):
    """One workflow command, whose properties are joined with commas."""
    properties = []
    if row["file"] and row["line"] and os.path.isfile(row["file"]):
        properties.append(f"file={escape(row['file'], True)},line={row['line']}")
    properties.append(f"title={escape(row['name'], True)}")
    return f"::{row['level']} {','.join(properties)}::{escape(row['name'] + ': ' + row['where'] + ' ' + str(row['detail']))}"


def write_summary(kind, title, rows, incomplete):
    summary = os.environ.get("GITHUB_STEP_SUMMARY")
    if not summary:
        return
    with open(summary, "a", encoding="utf-8") as out:
        out.write(f"## {title}: {len(rows)} findings\n\n")
        if incomplete:
            status, error_log = incomplete
            out.write(f"The scan did not complete: govulncheck exited with status {status}.\n\n")
            if error_log.strip():
                out.write("```\n" + "\n".join(error_log.strip().splitlines()[-ERROR_LOG_LINES:]) + "\n```\n\n")
        if not rows and not incomplete:
            out.write("Nothing to report.\n")
        elif rows:
            out.write("| Finding | Where | Detail |\n| --- | --- | --- |\n")
            for row in rows[:ROWS]:
                name = f"[{row['name']}]({row['url']})" if row["url"] else row["name"]
                out.write(f"| {name} | {cell(row['where'])} | {cell(row['detail'])} |\n")
            if len(rows) > ROWS:
                out.write(f"\nAnd {len(rows) - ROWS} more.\n")
            if kind == "secrets":
                out.write("\nEach one is in a commit of this change. Remove the secret, and revoke it if it was real.\n")


def main():
    kind, path = sys.argv[1], sys.argv[2]
    module_directory = "."
    incomplete = None
    if kind == "govulncheck":
        module_directory, status, error_log = sys.argv[3], int(sys.argv[4]), sys.argv[5]
        if status not in COMPLETE:
            incomplete = (status, load(error_log))
    text = load(path)
    rows = list(KINDS[kind](text, module_directory) if kind == "govulncheck" else KINDS[kind](text))

    title = TITLE[kind] + (f" in `{module_directory}`" if kind == "govulncheck" and module_directory != "." else "")
    write_summary(kind, title, rows, incomplete)

    for row in rows:
        print(annotation(row))
    if incomplete:
        first = next((line for line in incomplete[1].splitlines() if line.strip()), "no output")
        print(f"::error::govulncheck could not scan {module_directory}: {escape(first)}")

    levels = Counter(row["level"] for row in rows)
    label = kind + (f" ({module_directory})" if kind == "govulncheck" and module_directory != "." else "")
    print(f"scan {label}: {len(rows)} findings ({levels['error']} error, {levels['warning']} warning, "
          f"{levels['notice']} notice)" + (f"; the scan did not complete (exit status {incomplete[0]})"
                                           if incomplete else ""))

    # The scan step of the other scanners fails by itself; this script fails the
    # step only for govulncheck, whose report is all there is.
    if incomplete or (kind == "govulncheck" and levels["error"]):
        sys.exit(1)


if __name__ == "__main__":
    main()
