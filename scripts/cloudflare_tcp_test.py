#!/usr/bin/env python3
"""Compile the actual BPF arithmetic helper on the host and check its boundaries."""
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class DeliveryRateTest(unittest.TestCase):
    def test_actual_c_helper_handles_real_tcp_round_sizes(self):
        source = (ROOT / 'internal/cftcp/bpf/algorithm.bpf.c').read_text(encoding='utf-8')
        helper = re.search(r'INLINE u64 delivery_rate\([^\n]+', source).group()
        compiler = shutil.which('clang') or shutil.which('cc')
        self.assertIsNotNone(compiler, 'A host C compiler is required for the TCP arithmetic gate')
        cases = [(0, 0), (1, 0), (1, 1), (4294, 10**9), (4295, 10**9),
                 (4 << 20, 10**9), (4613734, 10**9), (3774873, 10**9),
                 (0xffffffff, 1), (0xffffffff, 10**12)]
        declarations = ','.join('{%dULL,%dULL}' % case for case in cases)
        program = ('#include <stdint.h>\n#include <stdio.h>\n'
                   'typedef uint32_t u32; typedef uint64_t u64;\n#define INLINE static inline\n'
                   + helper + '\nint main(void){u64 cases[][2]={' + declarations + '};'
                   'for(unsigned i=0;i<sizeof(cases)/sizeof(cases[0]);i++)'
                   'printf("%llu\\n",(unsigned long long)delivery_rate((u32)cases[i][0],cases[i][1]));}\n')
        with tempfile.TemporaryDirectory(prefix='fncpn-tcp-arithmetic-') as directory:
            path = Path(directory)
            (path / 'check.c').write_text(program, encoding='utf-8')
            subprocess.run([compiler, '-std=c11', '-Wall', '-Werror', '-O2',
                            str(path / 'check.c'), '-o', str(path / 'check')], check=True)
            actual = list(map(int, subprocess.check_output([str(path / 'check')], text=True).split()))
        expected = [size * 10**9 // ns if ns else 0 for size, ns in cases]
        self.assertEqual(actual, expected)
        self.assertGreaterEqual(actual[6] * 100, actual[5] * 105)
        self.assertLess(actual[7] * 100, actual[5] * 105)


if __name__ == '__main__':
    unittest.main()
