#!/usr/bin/env node
'use strict';

// Dedicated `ork` entrypoint so Windows shims (`ork.cmd`) preserve argv[1]
// ending in `ork.js` and report `ork` as the invoked command name.

const { invokedAs } = require('../lib/binary');
const { main } = require('./orchestrai');

const prog = invokedAs(process.env, process.argv[1] || 'ork.js');
main(prog)
  .then(code => process.exit(code))
  .catch(err => {
    process.stderr.write(`ork: ${err && err.message ? err.message : String(err)}\n`);
    process.exit(1);
  });
