// Compile every Go recipe against the SDK in this repository, so a copied recipe always builds.
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

const ROOT = resolve(import.meta.dirname, '..');
const blocks = (file) => [...readFileSync(join(ROOT, file), 'utf8').matchAll(/```go\r?\n([\s\S]*?)```/g)].map((m) => m[1]);
const [shared, ...recipes] = blocks('docs/guides/recipes.md');
const types = shared.slice(shared.indexOf('type Order'));
const tutorial = blocks('docs/guides/tutorial.md')[0];

const dir = mkdtempSync(join(tmpdir(), 'sutra-docs-'));
const go = (...args) => execFileSync('go', args, { cwd: dir, stdio: 'inherit' });
try {
  writeFileSync(join(dir, 'go.mod'), `module docscheck\n\ngo 1.26\n\nrequire github.com/debrajrout/sutra/sdk v0.0.0\n\nreplace github.com/debrajrout/sutra/sdk => ${JSON.stringify(join(ROOT, 'sdk'))}\n`);
  mkdirSync(join(dir, 'recipes'));
  mkdirSync(join(dir, 'tutorial'));
  writeFileSync(join(dir, 'recipes/recipes.go'), `package recipes

import (
	"context"
	"errors"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

func importRow(context.Context, int) error { return nil }

${types}
${recipes.join('\n')}`);
  writeFileSync(join(dir, 'tutorial/main.go'), tutorial);
  go('mod', 'tidy');
  go('vet', './...');
  console.log(`Compiled ${recipes.length} recipes and the tutorial`);
} finally {
  rmSync(dir, { recursive: true, force: true });
}
