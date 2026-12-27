"""The fleet script finds what Preflight started. A stand-in for docker answers it and notes what it was asked."""
import os
import pathlib
import subprocess
import tempfile
import unittest

from standin import HERE

DOCKER = """#!/usr/bin/env bash
echo "$*" >> "$NOTES"
case "$*" in
  "ps -q --filter label=preflight.node=aws_eks_cluster.services") printf '%s' "$SERVICES" ;;
  "ps -q --filter network=preflight-net-1") printf 'services\\nother\\nfloci\\n' ;;
  "ps -aq "*) printf '%s' "$DRIVING" ;;
  "port services 8080/tcp") echo 127.0.0.1:55001 ;;
  "port floci 4566/tcp") printf '0.0.0.0:55002\\n[::]:55002\\n' ;;
  "port "*) echo "Error: No public port" >&2; exit 1 ;;
  "inspect --format {{range .Config.Env}}"*) printf 'PATH=/bin\\nAWS_ENDPOINT_URL=%s\\nAWS_REGION=eu-west-1\\n' "$ENDPOINT" ;;
  "inspect --format {{index .Config.Labels \\"preflight.aws\\"}} services") echo "$LABEL" ;;
  "inspect --format {{range \\$name"*) echo "preflight-net-1 " ;;
  "inspect --format {{.State.Running}}"*) echo "$RUNNING" ;;
esac
"""


class Script(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.folder = pathlib.Path(folder.name)
        for name, text in (("docker", DOCKER), ("sleep", "#!/bin/sh\n")):
            (self.folder / name).write_text(text)
            (self.folder / name).chmod(0o755)

    def fleet(self, *words, **answers):
        notes = self.folder / "notes"
        notes.write_text("")
        environment = {**os.environ, "PATH": f"{self.folder}:{os.environ['PATH']}", "NOTES": str(notes), "SERVICES": "services", "DRIVING": "",
                       "LABEL": "", "ENDPOINT": "http://floci:4566", "RUNNING": "true", **answers}
        done = subprocess.run([str(HERE / "fleet"), *words], env=environment, capture_output=True, text=True, timeout=30)
        self.asked = notes.read_text()
        self.started = next((line for line in self.asked.splitlines() if line.startswith("run ")), "")
        return done.returncode, done.stdout + done.stderr

    def assert_started_with(self, aws, api):
        self.assertRegex(self.started, rf"AWS_ENDPOINT_URL=http://(127\.0\.0\.1|localhost|\[::1\]|host\.docker\.internal):{aws} .*AWS_REGION=eu-west-1 "
                                       rf".*FLEET_API=http://(127\.0\.0\.1|host\.docker\.internal):{api} ")

    def test_finds_the_local_aws(self):
        # AWS_ENDPOINT_URL is the address that Preflight made for the fleet services alone. The vehicles do not use it.
        own = "http://floci-aws-eks-cluster-services-1a2b3c:4566"
        for label, endpoint, port in (("http://127.0.0.1:55003", own, 55003),
                                      ("http://localhost:4566", "http://host.docker.internal:51234", 4566),
                                      ("http://[::1]:4566", "http://host.docker.internal:51234", 4566)):
            with self.subTest(label):
                status, said = self.fleet("check", LABEL=label, ENDPOINT=endpoint)
                self.assertEqual(status, 0, said)
                self.assert_started_with(port, 55001)

    def test_finds_a_floci_on_another_computer(self):
        self.assertEqual(self.fleet("check", LABEL="http://10.0.0.5:4566", ENDPOINT="http://10.0.0.5:4566")[0], 0)
        self.assertIn("AWS_ENDPOINT_URL=http://10.0.0.5:4566 ", self.started)

    def test_finds_the_floci_of_an_older_preflight(self):
        for endpoint, port in (("http://floci:4566", 55002), ("http://floci-aws-eks-cluster-services-1a2b3c:4566", 55002),
                               ("http://host.docker.internal:4566", 4566)):
            with self.subTest(endpoint):
                status, said = self.fleet("drive", ENDPOINT=endpoint)
                self.assertEqual(status, 0, said)
                self.assert_started_with(port, 55001)

    def test_takes_the_addresses_it_is_given(self):
        words = "drive", "--aws", "http://localhost:4577/", "--region", "eu-west-1", "--api", "http://127.0.0.1:8080", "--vehicles", "3"
        self.assertEqual(self.fleet(*words, SERVICES="")[0], 0)
        self.assert_started_with(4577, 8080)
        self.assertIn("drive.py --vehicles 3", self.started)

    def test_says_what_is_missing(self):
        for words, answers, wanted in ((["check"], {"SERVICES": ""}, "no Floci was found. Build the design with its sample code"),
                                       (["check"], {"SERVICES": "a\nb"}, "run more than once"),
                                       (["drive"], {"RUNNING": "false"}, "did not start"),
                                       (["drive", "--wait", "3"], {}, "goes with check"),
                                       (["check", "--wait"], {}, "needs a value"),
                                       (["check", "--other", "3"], {}, "no option --other")):
            with self.subTest(words):
                status, said = self.fleet(*words, **answers)
                self.assertEqual(status, 1)
                self.assertIn(wanted, said)

    def test_stop(self):
        self.assertIn("No vehicles", self.fleet("stop")[1])
        self.assertEqual(self.fleet("stop", DRIVING="abc")[0], 0)
        self.assertRegex(self.asked, r"stop -t \d+ \S+\nrm \S+\n$")

    def test_help(self):
        self.assertEqual(self.fleet("--help")[0], 0)
        self.assertEqual(self.fleet()[0], 2)


if __name__ == "__main__":
    unittest.main()
