"""Read-only collector regressions, without a service or an audio device."""
import importlib.util
import json
import os
from pathlib import Path
import sys
import tarfile
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('collector',Path(__file__).resolve().parents[1]/'tools/check-live.py')
c = importlib.util.module_from_spec(spec)
spec.loader.exec_module(c)


class Acceptance(unittest.TestCase):
    def test_counter(self):
        for x,y,expected,delta in [(0,0,'NO_ISSUE_REPORTED',0),(2,4,'ISSUE_OBSERVED',2),
                                   (2,1,'COUNTER_RESET',None),(None,0,'XRUN_UNKNOWN',None),
                                   (None,None,'XRUN_UNKNOWN',None),(0,None,'XRUN_UNKNOWN',None)]:
            self.assertEqual(c.assess(x,y,'complete',1800,'no'),(expected,delta))

    def test_limits(self):
        self.assertEqual(c.assess(0,0,'complete',1799,'no')[0],'SHORT_RUN')
        self.assertEqual(c.assess(3,3,'interrupted',2000,'no'),('INTERRUPTED',None))
        self.assertEqual(c.assess(0,0,'complete',1800,'yes')[0],'ISSUE_OBSERVED')
        self.assertEqual(c.assess(0,0,'complete',1800,'')[0],'LISTENING_UNKNOWN')

    def test_proc_stat(self):
        with patch.object(c,'read',return_value='22 (a ) b) S '+'0 '*10+'12 4 '+'0 '*6+'987'):
            self.assertEqual(c.process(22),('987',16))
        with patch.object(c,'read',return_value=None):
            self.assertIsNone(c.process(22))

    def test_missing_counter_source(self):
        info = dict(engine_events=0, recoveries=0, coverage='cursor_found',
                    settings={'state':'running'}, reported_underrun_counts=[])
        self.assertEqual(c.review('NO_ISSUE_REPORTED',info,True,None),'COUNTER_SOURCE_UNKNOWN')
        self.assertEqual(c.review('NO_ISSUE_REPORTED',info,True,'host display'),'NO_ISSUE_REPORTED')

    def test_ppdl_main_name(self):
        with patch.object(c,'read',return_value='ppdl_main'), patch.object(c,'process',return_value=('9',0)), \
             patch.object(c,'command',return_value='MainPID=841\nActiveState=active'):
            self.assertEqual(c.detect(),(841,'9','systemd',True))

    def test_settings(self):
        start = 'Audio started. ALSA, hw:Interface, 32-bit integer little-endian, 48000, 128x3, device: 8/8'
        cfg = c.settings([('x',1,start),('y',2,'armv8-a A2 weight=0')])
        self.assertEqual(cfg,dict(state='running',rate=48000,frames=128,periods=3))
        c.check_settings(cfg,48000,128)
        with self.assertRaises(ValueError):
            c.check_settings(cfg,48000,64)
        with self.assertRaises(ValueError):
            c.check_settings(cfg,44100,128)
        with self.assertRaises(ValueError):
            c.check_settings(c.settings([('z',3,'Audio thread terminated.')]),48000,128)
        self.assertEqual(c.settings([('z',3,'Audio started. unknown')]),{'state':'unknown'})

    def test_journal(self):
        old=[('a',1,'Audio started. ALSA, hw:Interface, S32_LE, 48000, 64x3, device: 8/8'),
             ('b',2,'Recovering from ALSA output underrun.')]
        now=old+[(str(i),i,'Recovering from ALSA output underrun.') for i in range(4,10)]
        now.extend([('c',10,'Audio underrun count: 6'),('d',14,'Audio thread terminated.')])
        info=c.journal_summary(old,now,3,12)
        self.assertEqual(info['recoveries'],6)
        self.assertEqual(info['reported_underrun_counts'],[6])
        self.assertEqual(c.review('SHORT_RUN',info,True,None),'ISSUE_OBSERVED')
        self.assertEqual(c.review('SHORT_RUN',c.journal_summary(old,now,3,15),True,None),'INTERRUPTED')
        for last in [[],now[2:]]:
            info=c.journal_summary(old,last,3,12)
            self.assertIsNone(info['recoveries'])
            self.assertEqual(c.review('NO_ISSUE_REPORTED',info,True,'meter'),'JOURNAL_UNKNOWN')
        good=c.journal_summary(old,old,3,12)
        self.assertEqual(good['recoveries'],0)
        self.assertEqual(c.review('NO_ISSUE_REPORTED',good,True,None),'COUNTER_SOURCE_UNKNOWN')

    def test_pid_filter(self):
        rows = [dict(_PID=str(pid),__CURSOR=str(i),__MONOTONIC_TIMESTAMP=str(ts),MESSAGE="event")
                for i,(pid,ts) in enumerate([(841,1),(843,2000000),(841,3000000)])]
        with patch.object(c.subprocess,'check_output',return_value='\n'.join(map(json.dumps,rows)).encode()):
            self.assertEqual(c.journal(841,str(os.sysconf('SC_CLK_TCK')),False),[('2',3000000,'event')])
        with patch.object(c.subprocess,'check_output',side_effect=PermissionError):
            self.assertEqual(c.journal(841,'9',False),[])

    def collect(self, changed):
        with tempfile.TemporaryDirectory() as td:
            cwd = Path.cwd()
            os.chdir(td)
            try:
                samples=[('9',100)]*3+[('10' if changed else '9',120)]*2
                audio = [('a',1,'Audio started. ALSA, hw:Interface, S32_LE, 48000, 64x3, device: 8/8')]
                with patch.object(c,'journal',return_value=audio), patch.object(sys,'argv',['check-live','--frames','64','--chain','resomatcha-nam','--pid','123']), \
                     patch.object(c,'read',side_effect=lambda p:'pipedald' if p.endswith('/comm') else None), \
                     patch.object(c,'command',return_value=None), patch.object(c,'process',side_effect=samples), \
                     patch.object(c,'ask',side_effect=['test','model','meter',4,4,'no',24]), \
                     patch.object(c.time,'sleep'), patch.object(c.time,'monotonic',side_effect=[0,0,1800,1800]):
                    self.assertEqual(c.main(),int(changed))
                with tarfile.open(next(Path('.').glob('*.tar.gz'))) as archive:
                    self.assertEqual(set(archive.getnames()),{'report.json','samples.csv'})
                    report=json.load(archive.extractfile('report.json'))
                    self.assertIsNone(report['peak_sampled_temp_c'])
                    self.assertEqual(report['release_result'],'NOT_QUALIFIED')
                    self.assertEqual(report['observation'],'INTERRUPTED' if changed else 'NO_ISSUE_REPORTED')
                    self.assertEqual(report['xruns_delta'],None if changed else 0)
            finally:
                os.chdir(cwd)

    def test_full_session(self):
        self.collect(False)

    def test_process_restart(self):
        self.collect(True)


if __name__ == '__main__':
    unittest.main()
