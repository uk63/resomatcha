#!/usr/bin/env python3
"""Synthetic bass response, format and mismatched-axis checks."""
import sys, pathlib, tempfile, subprocess
import numpy as np
from test_numeric import check_reference
cli = sys.argv[1]
with tempfile.TemporaryDirectory() as tmp:
    p=pathlib.Path(tmp)
    # One synthetic pair exercises the full reference model without vendor data.
    f=np.arange(42,24001); s=np.r_[.1,1+np.exp(-((f-900)/250)**2)];t=np.r_[.2,.5+np.exp(-((f-1200)/900)**2)]
    check_reference(cli, p, 42, s, t, [.000970812, .010324092, .051238853, .007624834,
                                  .031325009, -.001870063, 2.020116e-5, -2.66567e-7],
                    .738706614, 683)
    (p/'g.txt').write_text('1\n'+'1\n'*23918)
    (p/'out.wav').unlink(missing_ok=True)
    bad=subprocess.run([cli,'ir',p/'s.txt',p/'g.txt','-o',p/'out.wav','--algorithm','reference','--rate','48000'],capture_output=True);assert bad.returncode!=0
