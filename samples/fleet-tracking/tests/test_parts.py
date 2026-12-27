"""What Preflight reads from preflight.json fits the code, the images and the design."""
import json
import re
import unittest

from standin import HERE

SPEC = json.loads((HERE / "preflight.json").read_text())
DESIGN = json.loads((HERE.parent.parent / "golden" / "templates" / SPEC["template"] / "canvas.json").read_text())


class Parts(unittest.TestCase):
    def test_every_part_is_in_the_design(self):
        nodes = {node["id"]: node["service_id"] for node in DESIGN["nodes"]}
        self.assertEqual({part["node_id"]: part["service_id"] for part in SPEC["parts"]},
                         {part["node_id"]: nodes[part["node_id"]] for part in SPEC["parts"]})

    def test_every_file_that_an_image_copies_is_there(self):
        for dockerfile in [part["dockerfile"] for part in SPEC["parts"]] + ["vehicles/Dockerfile"]:
            for line in re.findall(r"^COPY (.+)$", (HERE / dockerfile).read_text(), re.M):
                for source in line.split()[:-1]:
                    self.assertTrue(list(HERE.glob(source)), f"{dockerfile}: {source}")

    def test_the_code_gets_the_variables_it_reads(self):
        for part in SPEC["parts"]:
            code = (HERE / part["dockerfile"]).with_name("app.py").read_text()
            call = re.search(r"fleet\.needs\(\s*os\.environ,([^)]*)\)", code)
            needed = set(re.findall(r'"(\w+)"', call[1])) if call else set()
            self.assertLessEqual(needed, set(part["env_map"].values()), part["node_id"])

    def test_the_names_are_those_of_boxes_in_the_design(self):
        labels = {re.sub(r"[^A-Z0-9]+", "_", node["label"].upper()).strip("_") for node in DESIGN["nodes"]}
        for part in SPEC["parts"]:
            for name in part["env_map"]:
                label = re.fullmatch(r"PREFLIGHT_[A-Z]+_(.+)_(NAME|URL|ARN)", name)[1]
                self.assertIn(label, labels)


if __name__ == "__main__":
    unittest.main()
