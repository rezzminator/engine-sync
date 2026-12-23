#!/usr/bin/env python3
"""Capture compiler-owned files and links using an explicitly selected producer,
once per orientation: golden/artifacts.json compiled, golden/artifacts-native.json native."""
import argparse
import base64
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--binary', type=Path, required=True)
parser.add_argument('--fixture', choices=['plain', 'integration'], required=True)
args = parser.parse_args()
fixture = Path(__file__).resolve().parent.parent / 'testdata/projects' / args.fixture
scratch = Path(os.environ.get('TMPDIR','/tmp'))
scratch.mkdir(parents=True, exist_ok=True)
# The orientation each golden is produced under; internal/cli/golden_test.go reads the same two.
goldens = [('compiled', 'artifacts.json'), ('native', 'artifacts-native.json')]
for orientation, golden in goldens:
  with tempfile.TemporaryDirectory(prefix='golden-', dir=scratch) as temporary:
    jail = Path(temporary)
    shutil.copytree(fixture / 'input', jail, dirs_exist_ok=True)
    root, home = jail / 'project', jail / 'home'
    if orientation != 'compiled':
        # Compiled is the default; native is set in the copied project's configuration.
        config = root / '.claude' / 'engine-sync.json'
        text = config.read_text().lstrip() if config.exists() else '{"version":1}'
        if not text.startswith('{'):
            raise SystemExit(f'{config} is not a JSON object')
        config.parent.mkdir(parents=True, exist_ok=True)
        config.write_text('{"orientation":"' + orientation + '",' + text[1:])
    env = {key: value for key, value in os.environ.items()
           if not key.startswith(('ENGINE_SYNC_', 'XDG_', 'CLAUDE_', 'CODEX_'))}
    env.update(HOME=str(home), TMPDIR=str(scratch),
               XDG_STATE_HOME=str(jail / 'state'), XDG_DATA_HOME=str(home / '.local/share'),
               CLAUDE_PROJECT_DIR=str(root), GIT_CONFIG_GLOBAL='/dev/null', GIT_CONFIG_NOSYSTEM='1')
    # An OpenCode that has run here, whatever this machine's PATH holds.
    (home / '.local/share/opencode').mkdir(parents=True, exist_ok=True)
    commands = [['build', str(root)], ['check', str(root)], ['global']]
    if args.fixture == 'integration':
        commands[-1] += ['--source-repo', str(root)]
    for command in commands:
        result = subprocess.run([str(args.binary.resolve()), *command], env=env,
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        if result.returncode:
            raise SystemExit(result.stdout.decode() + result.stderr.decode())
    artifacts = {}
    for label, surface in [('project', root), ('home', home)]:
        for path in sorted(surface.rglob('*')):
            name = path.relative_to(surface).as_posix()
            include = label == 'project' and (path.name == 'AGENTS.md' or
                      name.startswith(('.agents/', '.codex/', '.opencode/')))
            include |= label == 'home'
            if not include or path.is_dir() and not path.is_symlink():
                continue
            def normalize(text):
                text = text.replace(str(root), '{project}').replace(str(home), '{home}').replace(str(jail), '{jail}')
                # The OpenCode hook's digest covers its command, which names the jail.
                return re.sub(r'const VERSION = "[0-9a-f]{64}"', 'const VERSION = "{digest}"', text)
            if path.is_symlink():
                artifact = {'kind': 'link', 'target': normalize(os.readlink(path))}
            else:
                mode = path.stat().st_mode & 0o777
                try:
                    lines = normalize(path.read_text()).splitlines(keepends=True)
                    artifact = {'kind': 'file', 'content': ''.join(lines), 'mode': mode}
                except UnicodeDecodeError:
                    # Not text: its exact bytes, base64, as internal/cli/golden_test.go records them.
                    artifact = {'kind': 'bytes', 'content': base64.b64encode(path.read_bytes()).decode(), 'mode': mode}
            artifacts[label + '/' + name] = artifact
    output = fixture / 'golden' / golden
    output.parent.mkdir(exist_ok=True)
    output.write_text(json.dumps(artifacts, indent=2, sort_keys=True, ensure_ascii=False) + '\n')
    print(f'{args.fixture} {orientation}: {len(artifacts)} artifacts; producer {args.binary.name}')
