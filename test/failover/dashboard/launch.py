"""Start a logged-in macOS user's local viewer independently of the terminal."""
from pathlib import Path
import os
import plistlib
import shutil
import subprocess
import sys

root = Path(sys.argv[1]).resolve(strict=True)
dest = root/'viewer'
dest.mkdir(mode=0o700,exist_ok=True)
for name in ['server.py','index.html','style.css','app.js','mark.svg']:
    shutil.copyfile(Path(__file__).with_name(name),dest/name)
label = 'local.'+root.name.lower()+'.viewer'
plist = dest/'viewer.plist'
plist.write_bytes(plistlib.dumps(dict(Label=label,RunAtLoad=True,
    ProgramArguments=[sys.executable,'-u',str(dest/'server.py'),str(root),'--replication'],
    EnvironmentVariables={'PATH':os.environ['PATH'],'HOME':str(Path.home())},
    WorkingDirectory=str(dest),StandardErrorPath=str(dest/'errors.log'),
    StandardOutPath=str(dest/'server.log'))))
subprocess.run(['launchctl','bootstrap','gui/'+str(os.getuid()),str(plist)],check=True)
print('http://127.0.0.1:18763/')
