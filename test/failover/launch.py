import os
from pathlib import Path
import plistlib
import shutil
import subprocess
import sys

root = Path(__file__).resolve().parent
if not (root/'out/starts.tsv').stat().st_size or (root/'monitor.lock').exists():
    raise SystemExit('expected a new trial under load')
job = root/'job.plist'
job.write_bytes(plistlib.dumps(dict(
    Label='local.'+root.name.lower(),
    ProgramArguments=['/usr/bin/caffeinate','-i',sys.executable,'-u',str(root/'monitor.py')],
    WorkingDirectory=str(root),RunAtLoad=True,
    EnvironmentVariables={'HOME':str(Path.home()),'PATH':str(Path(shutil.which('docker')).parent)+':/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin'},
    StandardOutPath=str(root/'out/events.jsonl'),StandardErrorPath=str(root/'errors.log'))))
subprocess.run(['launchctl','bootstrap','gui/'+str(os.getuid()),str(job)],check=True)
