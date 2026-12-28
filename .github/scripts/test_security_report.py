#!/usr/bin/env python3
"""Runs the report script as the workflows do, and checks what it tells the run.

    python3 .github/scripts/test_security_report.py
"""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).with_name("security-report.py")


def frame(kind, **fields):
    return json.dumps({kind: fields})


CONFIG = frame("config", scanner_name="govulncheck", scanner_version="v1.11.0", go_version="go1.24.0",
               scan_level="symbol")
SBOM = frame("SBOM", go_version="go1.24.0", modules=[{"path": "example.com/app"}, {"path": "stdlib"}],
             roots=["example.com/app"])
FETCHING = frame("progress", message="Fetching vulnerabilities from the database...")
ANALYZING = frame("progress", message="Analyzing...")
ADVISORY = frame("osv", id="GO-2026-0001", summary="Header injection in a handler",
                 database_specific={"url": "https://pkg.go.dev/vuln/GO-2026-0001"})
# The first frame of a trace names the vulnerable symbol when the code calls it.
CALLED = frame("finding", osv="GO-2026-0001", fixed_version="v1.2.3", trace=[
    {"module": "golang.org/x/example", "version": "v1.2.2", "package": "golang.org/x/example",
     "function": "New", "position": {"filename": "example.go", "line": 31, "column": 6}},
    {"module": "example.com/app", "package": "example.com/app/pkg", "function": "Serve",
     "position": {"filename": "pkg/serve.go", "line": 12, "column": 9}}])
IMPORTED = frame("finding", osv="GO-2026-0001", fixed_version="v1.2.3", trace=[
    {"module": "golang.org/x/example", "version": "v1.2.2", "package": "golang.org/x/example"}])
# The same vulnerability as IMPORTED, with another advisory for a vulnerability nothing calls.
ADVISORY_2 = frame("osv", id="GO-2026-0002", summary="Decompression bomb", database_specific={"url": ""})
IMPORTED_2 = frame("finding", osv="GO-2026-0002", fixed_version="", trace=[
    {"module": "stdlib", "version": "go1.24.0", "package": "archive/zip"}])
LOAD_ERROR = ("govulncheck: loading packages: There are errors with the provided package patterns:\n"
              "    example.com/app/pkg: cannot find module providing package golang.org/x/missing\n")


class ReportTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.summary = Path(self.directory.name, "summary.md")

    def write(self, name, text):
        path = Path(self.directory.name, name)
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8")
        return str(path.relative_to(self.directory.name))

    def report(self, *arguments):
        """Runs the script in the temporary directory, as the workflow runs it in the checkout."""
        environment = dict(os.environ, GITHUB_STEP_SUMMARY=str(self.summary), GITHUB_EVENT_NAME="push",
                           GITHUB_REPOSITORY="example/app")
        result = subprocess.run([sys.executable, str(SCRIPT), *arguments], cwd=self.directory.name,
                                env=environment, capture_output=True, text=True)
        return result.returncode, result.stdout, (self.summary.read_text(encoding="utf-8")
                                                  if self.summary.exists() else "")

    def govulncheck(self, stream, status=0, errors="", module="services/app"):
        """A scan of one module in a subdirectory, with the files its findings point at."""
        self.write(f"{module}/pkg/serve.go", "package pkg\n")
        report = self.write("govulncheck.json", "".join(stream))
        error_log = self.write("govulncheck.log", errors)
        return self.report("govulncheck", report, module, str(status), error_log)

    def test_a_scan_that_finds_nothing_passes(self):
        status, output, summary = self.govulncheck([CONFIG, SBOM, FETCHING, ANALYZING])
        self.assertEqual(status, 0, output)
        self.assertEqual(output, "scan govulncheck (services/app): 0 findings (0 error, 0 warning, 0 notice)\n")
        self.assertIn("## Vulnerabilities the code reaches in `services/app`: 0 findings\n\nNothing to report.\n", summary)

    def test_a_vulnerability_no_code_calls_is_a_notice(self):
        status, output, summary = self.govulncheck([CONFIG, SBOM, ANALYZING, ADVISORY, IMPORTED])
        self.assertEqual(status, 0, output)
        self.assertIn("::notice title=GO-2026-0001::GO-2026-0001: golang.org/x/example@v1.2.2 imported without a call",
                      output)
        self.assertIn("| [GO-2026-0001](https://pkg.go.dev/vuln/GO-2026-0001) | golang.org/x/example@v1.2.2 |", summary)

    def test_a_vulnerability_the_code_reaches_fails_the_scan(self):
        status, output, summary = self.govulncheck([CONFIG, SBOM, ANALYZING, ADVISORY, CALLED, IMPORTED,
                                                    ADVISORY_2, IMPORTED_2])
        self.assertEqual(status, 1, output)
        self.assertEqual(output.splitlines()[:2], [
            "::error file=services/app/pkg/serve.go,line=12,title=GO-2026-0001::GO-2026-0001: "
            "golang.org/x/example@v1.2.2 Header injection in a handler, fixed in v1.2.3",
            "::notice title=GO-2026-0002::GO-2026-0002: stdlib@go1.24.0 imported without a call to the vulnerable "
            "function, fixed in no release"])
        self.assertIn("## Vulnerabilities the code reaches in `services/app`: 2 findings\n", summary)

    def test_a_report_from_a_scan_that_stopped_early_fails_even_with_findings(self):
        status, output, summary = self.govulncheck([CONFIG, ANALYZING, ADVISORY, CALLED, IMPORTED], status=1,
                                                   errors=LOAD_ERROR)
        self.assertEqual(status, 1, output)
        self.assertIn("The scan did not complete: govulncheck exited with status 1.\n\n```\n" + LOAD_ERROR + "```\n",
                      summary)
        self.assertIn("::error::govulncheck could not scan services/app: govulncheck: loading packages: There are "
                      "errors with the provided package patterns:\n", output)
        self.assertIn("the scan did not complete (exit status 1)", output)

    def test_the_configuration_alone_is_not_a_clean_scan(self):
        # What govulncheck writes when it cannot load the packages, which is all it wrote as a clean scan of nothing.
        status, output, summary = self.govulncheck([CONFIG], status=1, errors=LOAD_ERROR)
        self.assertEqual(status, 1, output)
        self.assertIn("## Vulnerabilities the code reaches in `services/app`: 0 findings\n\nThe scan did not complete",
                      summary)
        self.assertNotIn("Nothing to report.", summary)

    def test_an_abnormal_exit_fails_the_scan(self):
        status, output, _ = self.govulncheck([], status=2, errors="flag provided but not defined: -formatx")
        self.assertEqual(status, 1, output)
        self.assertIn("::error::govulncheck could not scan services/app: flag provided but not defined: -formatx", output)

    def test_annotations_join_their_properties_with_commas(self):
        self.write("deploy.yaml", "apiVersion: apps/v1\n")
        finding = {"ID": "AVD-DS-0001", "Title": "Root user", "Severity": "HIGH", "Status": "FAIL",
                   "CauseMetadata": {"StartLine": 12}, "PrimaryURL": "https://avd.aquasec.com/misconfig/ds001"}
        report = self.write("trivy-misconfig.json", json.dumps({"Results": [
            {"Target": "deploy.yaml", "Misconfigurations": [finding]},
            {"Target": "gone.yaml", "Misconfigurations": [dict(finding, ID="AVD-DS-0002", Title="Latest tag",
                                                               CauseMetadata=None)]}]}))
        status, output, _ = self.report("misconfig", report)
        self.assertEqual(status, 0, output)
        self.assertEqual(output.splitlines()[:2], [
            "::warning file=deploy.yaml,line=12,title=AVD-DS-0001::AVD-DS-0001: deploy.yaml:12 Root user",
            "::warning title=AVD-DS-0002::AVD-DS-0002: gone.yaml:0 Latest tag"])

    def test_a_secret_is_an_error_with_its_commit(self):
        self.write(".env", "TOKEN=example\n")
        result = {"ruleId": "generic-api-key", "partialFingerprints": {"commitSha": "a" * 40, "date": "2026-12-01"},
                  "locations": [{"physicalLocation": {"artifactLocation": {"uri": ".env"}, "region": {"startLine": 1}}}]}
        report = self.write("gitleaks.sarif", json.dumps({"runs": [{"results": [result]}]}))
        status, output, summary = self.report("secrets", report)
        self.assertEqual(status, 0, output)
        self.assertEqual(output, "::error file=.env,line=1,title=generic-api-key::generic-api-key: .env:1 at commit "
                         "aaaaaaaaaaaa, 2026-12-01\nscan secrets: 1 findings (1 error, 0 warning, 0 notice)\n")
        self.assertIn("| [generic-api-key](https://github.com/example/app/commit/" + "a" * 40 + ") | .env:1 | at commit "
                      "aaaaaaaaaaaa, 2026-12-01 |\n\nEach one is in a commit of this change.", summary)


if __name__ == "__main__":
    unittest.main()
