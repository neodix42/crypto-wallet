#!/usr/bin/env python3
"""Pre-input diagnostics must explain startup failures without retaining workflow logs."""
import ast
import argparse
import contextlib
import hashlib
import io
import json
import os
import pathlib
import re
import select
import signal
import socket
import struct
import subprocess
import sys
import tempfile
import time
import unittest
from types import SimpleNamespace
from unittest import mock

from PIL import Image, ImageOps, ImageDraw

ROOT = pathlib.Path(__file__).resolve().parents[1]
CURRENT_UI = '--current-ui' in sys.argv
if not CURRENT_UI:
    tree = ast.parse((ROOT / 'scripts/packaged-recovery.py').read_text())
    node = next(n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name == 'wait_for_startup')
    scope = {'time': time}
    exec(compile(ast.Module(body=[node], type_ignores=[]), 'startup-test-helper', 'exec'), scope)
    wait_for_startup = scope['wait_for_startup']


def wallet_header_fixture(y=500,x=160):
    cells=(('Network',0,80),('Native',100,50),('balance',155,55),('In',220,20),('USD',250,35),('Receive',340,75),('address',425,80))
    return [['5','1','1','1','1','1',str(x+offset),str(y),str(width),'18','99',text] for text,offset,width in cells]

class StartupDiagnostics(unittest.TestCase):
    def test_exited_process_retains_bounded_preinput_diagnostic_and_exit(self):
        with tempfile.TemporaryFile(mode='w+') as log:
            process = subprocess.Popen([sys.executable, '-c', 'import sys; print("public startup sandbox prerequisite failed",file=sys.stderr); sys.exit(23)'], stdout=log, stderr=log)
            process.wait(timeout=5)
            report = {}
            with self.assertRaisesRegex(RuntimeError, 'startupFailures'):
                wait_for_startup(SimpleNamespace(windows=lambda: []), process, log, report)
            failure = report['startupFailures'][0]
            self.assertEqual(failure['exitCode'], 23)
            self.assertEqual(failure['phase'], 'before credential or phrase entry')
            self.assertIn('sandbox prerequisite failed', failure['log'])
            self.assertFalse(failure['logTruncated'])

    def test_successful_public_startup_never_retains_workflow_log(self):
        class NoRead:
            def flush(self):
                raise AssertionError('must not read a successful workflow log')
        report = {}
        wait_for_startup(SimpleNamespace(windows=lambda: [(1, 'CryptoWallet')]), SimpleNamespace(poll=lambda: None), NoRead(), report)
        self.assertEqual(report, {})

    def test_timeout_and_large_diagnostics_stay_bounded(self):
        report = {}
        with self.assertRaisesRegex(RuntimeError, 'public window'):
            wait_for_startup(SimpleNamespace(windows=lambda: []), SimpleNamespace(poll=lambda: None), io.StringIO('x' * 20000), report, seconds=0)
        self.assertEqual(len(report['startupFailures'][0]['log']), 16384)
        self.assertTrue(report['startupFailures'][0]['logTruncated'])
        self.assertIsNone(report['startupFailures'][0]['exitCode'])


class WailsDisplayStartup(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/test-wails-security.py').read_text())
        names=('x11_setup_ready','owned_x11_diagnostics','wait_private_x11','private_x11_attempt','retryable_x11_startup','private_x11_display')
        functions=[node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name in names]
        self.scope={'contextlib':contextlib,'os':os,'re':re,'select':select,'signal':signal,
                    'socket':socket,'struct':struct,'subprocess':subprocess,'sys':sys,
                    'tempfile':tempfile,'time':time,'Path':pathlib.Path}
        exec(compile(ast.Module(body=functions,type_ignores=[]),'owned-x11-startup-helper','exec'),self.scope)
        self.folder=tempfile.TemporaryDirectory(prefix='wallet-owned-x11-')
        self.addCleanup(self.folder.cleanup)
        self.report={}

    def emitter(self,body):
        path=pathlib.Path(self.folder.name)/'owned-display'
        path.write_text('#!'+sys.executable+'\nimport os,sys,time,signal\nfd=int(sys.argv[sys.argv.index("-displayfd")+1])\n'+body+'\n')
        path.chmod(0o700)
        return str(path)

    def test_stderr_larger_than_pipe_capacity_cannot_block_announcement_and_is_reaped(self):
        emitter=self.emitter('os.write(2,b"PUBLIC_XVFB_DIAGNOSTIC\\n"*16384)\nos.write(fd,b"181\\n")\ntime.sleep(60)')
        self.scope['x11_setup_ready']=mock.Mock(return_value=True)
        with self.scope['private_x11_display'](emitter,self.report) as number:
            self.assertEqual(number,'181')
            self.assertGreater(self.report['displayStartup']['stderrBytes'],65536)
        self.assertEqual(self.report['displayCleanup']['status'],'PASS')
        self.assertEqual(self.report['displayStartup']['status'],'READY')
        self.assertNotIn('stderrTail',self.report['displayStartup'])

    def test_partial_newline_and_socket_readiness_are_both_required(self):
        emitter=self.emitter('os.write(fd,b"18")\ntime.sleep(.02)\nos.write(fd,b"1\\n")\ntime.sleep(60)')
        self.scope['x11_setup_ready']=mock.Mock(side_effect=[False,False,True])
        with self.scope['private_x11_display'](emitter,self.report) as number:self.assertEqual(number,'181')
        self.assertEqual(self.scope['x11_setup_ready'].call_count,3)
        self.assertTrue(all(call.args[0]=='181' and call.args[2]>1 for call in self.scope['x11_setup_ready'].call_args_list))

    def test_missing_newline_fails_within_budget_without_any_ambient_display_probe(self):
        emitter=self.emitter('os.write(fd,b"181")\ntime.sleep(60)')
        self.scope['x11_setup_ready']=mock.Mock(return_value=True)
        with self.assertRaisesRegex(RuntimeError,'did not announce readiness'):
            with self.scope['private_x11_display'](emitter,self.report,seconds=.1):self.fail('must not yield')
        self.scope['x11_setup_ready'].assert_not_called()
        self.assertFalse(self.report['displayStartup']['announcementReceived'])
        self.assertEqual(self.report['displayStartup']['announcementBytes'],3)
        self.assertEqual(len(self.report['displayAttempts']),1)
        self.assertEqual(self.report['displayCleanup']['status'],'PASS')

    def test_zero_byte_timeout_retries_once_with_fresh_pid_and_retains_failed_attempt(self):
        marker=pathlib.Path(self.folder.name)/'attempt-pids'
        body=('marker='+repr(str(marker))+'\n'
              'first=not os.path.exists(marker)\n'
              'with open(marker,"a") as output:output.write(str(os.getpid())+"\\n")\n'
              'if not first:os.write(fd,b"181\\n")\n'
              'time.sleep(60)')
        emitter=self.emitter(body)
        self.scope['x11_setup_ready']=mock.Mock(return_value=True)
        with self.scope['private_x11_display'](emitter,self.report,seconds=.3) as number:
            self.assertEqual(number,'181')
        pids=[int(value) for value in marker.read_text().split()]
        self.assertEqual(len(pids),2)
        self.assertNotEqual(*pids)
        self.scope['x11_setup_ready'].assert_called_once()
        self.assertEqual(self.scope['x11_setup_ready'].call_args.args[2],pids[1])
        attempts=self.report['displayAttempts']
        self.assertEqual(len(attempts),2)
        self.assertEqual(attempts[0]['displayStartup']['status'],'FAIL')
        self.assertTrue(attempts[0]['displayStartup']['timedOut'])
        self.assertEqual(attempts[0]['displayStartup']['announcementBytes'],0)
        self.assertEqual(attempts[0]['displayCleanup']['status'],'PASS')
        self.assertFalse(attempts[0]['displayCleanup']['forced'])
        self.assertEqual(attempts[1]['displayStartup']['status'],'READY')
        self.assertTrue(attempts[1]['displayStartup']['x11SetupVerified'])
        self.assertTrue(self.report['displayRetryRecovered'])

    def test_repeated_zero_byte_timeout_stops_after_two_owned_attempts(self):
        marker=pathlib.Path(self.folder.name)/'attempt-pids'
        emitter=self.emitter('with open('+repr(str(marker))+',"a") as output:output.write(str(os.getpid())+"\\n")\ntime.sleep(60)')
        self.scope['x11_setup_ready']=mock.Mock(return_value=True)
        with self.assertRaisesRegex(RuntimeError,'did not announce readiness'):
            with self.scope['private_x11_display'](emitter,self.report,seconds=.2):self.fail('must not yield')
        self.assertEqual(len(marker.read_text().split()),2)
        self.assertEqual(len(self.report['displayAttempts']),2)
        self.assertTrue(all(row['displayStartup']['status']=='FAIL' and row['displayCleanup']['status']=='PASS' for row in self.report['displayAttempts']))
        self.assertFalse(self.report['displayRetryRecovered'])
        self.scope['x11_setup_ready'].assert_not_called()

    def test_announced_but_unverified_setup_is_never_retried(self):
        emitter=self.emitter('os.write(fd,b"181\\n")\ntime.sleep(60)')
        self.scope['x11_setup_ready']=mock.Mock(return_value=False)
        with self.assertRaisesRegex(RuntimeError,'setup handshake'):
            with self.scope['private_x11_display'](emitter,self.report,seconds=.1):self.fail('must not yield')
        self.assertEqual(len(self.report['displayAttempts']),1)
        self.assertEqual(self.report['displayStartup']['announcementBytes'],4)
        self.assertTrue(self.report['displayStartup']['announcementReceived'])

    def test_retry_requires_exact_zero_byte_timeout_and_normal_owned_cleanup(self):
        safe={'displayStartup':{'status':'FAIL','timedOut':True,'announcementReceived':False,'announcementBytes':0,'exitCode':None},
              'displayCleanup':{'status':'PASS','forced':False,'exitCode':-signal.SIGTERM}}
        self.assertTrue(self.scope['retryable_x11_startup'](safe))
        for section,key,value in [('displayStartup','status','READY'),('displayStartup','timedOut',False),
                                  ('displayStartup','announcementReceived',True),('displayStartup','announcementBytes',1),
                                  ('displayStartup','announcementBytes','0'),('displayStartup','announcementBytes',False),
                                  ('displayStartup','exitCode',23),('displayCleanup','status','FAIL'),
                                  ('displayCleanup','forced',True),('displayCleanup','exitCode',23)]:
            changed={name:dict(fields) for name,fields in safe.items()}
            changed[section][key]=value
            with self.subTest(section=section,key=key,value=value):self.assertFalse(self.scope['retryable_x11_startup'](changed))

    def test_post_yield_policy_exception_never_enters_startup_retry_handler(self):
        emitter=self.emitter('os.write(fd,b"181\\n")\ntime.sleep(60)')
        self.scope['x11_setup_ready']=mock.Mock(return_value=True)
        self.scope['retryable_x11_startup']=mock.Mock(side_effect=AssertionError('policy failure reached startup retry'))
        with self.assertRaisesRegex(RuntimeError,'original security policy failure'):
            with self.scope['private_x11_display'](emitter,self.report):raise RuntimeError('original security policy failure')
        self.scope['retryable_x11_startup'].assert_not_called()
        self.assertEqual(len(self.report['displayAttempts']),1)
        self.assertEqual(self.report['displayCleanup']['status'],'PASS')

    def diagnostic_process(self):
        process=subprocess.Popen([sys.executable,'-c','import time; print("ready",flush=True); time.sleep(60)','PRIVATE_ARGV_CANARY'],stdout=subprocess.PIPE,text=True,start_new_session=True)
        self.assertEqual(process.stdout.readline(),'ready\n')
        def cleanup():
            if process.poll() is None:os.killpg(process.pid,signal.SIGTERM)
            process.wait(timeout=5)
            process.stdout.close()
        self.addCleanup(cleanup)
        return process

    def test_process_diagnostics_only_read_sanitized_owned_kernel_facts(self):
        process=self.diagnostic_process()
        paths=[]
        fields=[b'S']+[b'0']*20
        fields[11],fields[12]=b'17',b'29'
        def opened(path,*args,**kwargs):
            paths.append(str(path))
            if path.name=='stat':return io.BytesIO(str(process.pid).encode()+b' (PRIVATE_COMM_CANARY) '+b' '.join(fields))
            if path.name=='wchan':return io.BytesIO(b'PRIVATE_ENV_CANARY/../../secret\n')
            if path.name=='children':return io.BytesIO(((str(process.pid)+' ')*20).encode())
            raise AssertionError('unapproved process file')
        # The child list uses an owned PID repeatedly solely to exercise the
        # output bound; actual /proc direct-child lists contain distinct PIDs.
        with mock.patch.object(pathlib.Path,'open',opened):
            facts=self.scope['owned_x11_diagnostics'](process)
        self.assertEqual(facts['cpuTicks'],{'user':17,'system':29})
        self.assertEqual(facts['state'],'S')
        self.assertNotIn('waitChannel',facts)
        self.assertEqual(len(facts['children']),8)
        self.assertTrue(facts['childrenTruncated'])
        self.assertNotIn('CANARY',json.dumps(facts))
        self.assertTrue(all(path.rsplit('/',1)[-1] in ('stat','wchan','children') for path in paths))

    def test_process_diagnostics_recheck_owned_identity_before_every_read(self):
        process=self.diagnostic_process()
        original_open=pathlib.Path.open
        opened=[]
        def record(path,*args,**kwargs):
            opened.append(path.name)
            return original_open(path,*args,**kwargs)
        checks=0
        def group(pid):
            nonlocal checks
            checks+=1
            return process.pid if checks<=2 else process.pid+1
        with mock.patch.object(os,'getpgid',side_effect=group),mock.patch.object(pathlib.Path,'open',record):
            facts=self.scope['owned_x11_diagnostics'](process)
        self.assertTrue(facts['available'])
        self.assertEqual(opened,['stat'])
        with mock.patch.object(os,'getpgid',return_value=process.pid+1),mock.patch.object(pathlib.Path,'open') as read:
            self.assertFalse(self.scope['owned_x11_diagnostics'](process)['available'])
        read.assert_not_called()

    def test_invalid_oversized_or_multiple_announcements_never_reach_x11(self):
        self.scope['x11_setup_ready']=mock.Mock(return_value=True)
        for announcement in (b'../181\n',b'65536\n',b'181\n182\n',b'1'*17):
            emitter=self.emitter('os.write(fd,'+repr(announcement)+')\ntime.sleep(60)')
            with self.subTest(announcement=announcement),self.assertRaisesRegex(RuntimeError,'invalid announcement|oversized announcement'):
                with self.scope['private_x11_display'](emitter,self.report):self.fail('must not yield')
        self.scope['x11_setup_ready'].assert_not_called()

    def test_early_child_exit_reports_bounded_public_stderr_and_precise_exit_code(self):
        emitter=self.emitter('os.write(2,b"PUBLIC_STARTUP_ONLY\\n"*2048+b"PUBLIC_TAIL_CANARY\\n")\nos._exit(23)')
        self.scope['x11_setup_ready']=mock.Mock(return_value=True)
        with self.assertRaisesRegex(RuntimeError,'before readiness|before becoming ready'):
            with self.scope['private_x11_display'](emitter,self.report):self.fail('must not yield')
        diagnostic=self.report['displayStartup']
        # Closing the announcement FD may wake the parent just before the
        # exiting child becomes waitable; cleanup must still reap exact23.
        self.assertIn(diagnostic['exitCode'],(None,23))
        self.assertEqual(self.report['displayCleanup']['exitCode'],23)
        self.assertTrue(diagnostic['stderrTruncated'])
        self.assertLessEqual(len(diagnostic['stderrTail']),4096)
        self.assertIn('PUBLIC_TAIL_CANARY',diagnostic['stderrTail'])
        self.scope['x11_setup_ready'].assert_not_called()

    def test_diagnostic_tail_does_not_move_the_childs_shared_file_offset(self):
        server=SimpleNamespace(poll=lambda:None)
        with tempfile.TemporaryFile() as diagnostic:
            diagnostic.write(b'public diagnostic '*1000);diagnostic.flush()
            offset=diagnostic.tell()
            with self.assertRaisesRegex(RuntimeError,'did not announce readiness'):
                self.scope['wait_private_x11'](server,-1,diagnostic,self.report,seconds=0)
            self.assertEqual(diagnostic.tell(),offset)

    def connection(self,reply,peer_pid=1234,peer_uid=None):
        pending=bytearray(reply)
        connection=mock.MagicMock()
        connection.__enter__.return_value=connection
        connection.getsockopt.return_value=struct.pack('=iII',peer_pid,os.geteuid() if peer_uid is None else peer_uid,os.getegid())
        def read(count):
            chunk=bytes(pending[:min(count,3)]);del pending[:len(chunk)];return chunk
        connection.recv.side_effect=read
        return connection

    def reply(self,width=1280,height=800,accepted=1,major=11,units=None):
        body=bytearray(72);body[20]=1
        struct.pack_into('<HH',body,52,width,height)
        return struct.pack('<BBHHH',accepted,0,major,0,len(body)//4 if units is None else units)+body

    def test_owned_unix_socket_requires_complete_x11_setup_and_expected_screen(self):
        connection=self.connection(self.reply())
        with mock.patch.object(pathlib.Path,'is_socket',return_value=True),mock.patch.object(socket,'socket',return_value=connection):
            self.assertTrue(self.scope['x11_setup_ready']('181',1,1234))
        connection.connect.assert_called_once_with('/tmp/.X11-unix/X181')
        connection.sendall.assert_called_once_with(struct.pack('<BBHHHHH',ord('l'),0,11,0,0,0,0))

    def test_slow_fragmented_setup_uses_remaining_startup_budget_not_a_shorter_retry_timeout(self):
        connection=self.connection(self.reply())
        original=connection.recv.side_effect
        delayed=False
        def read(count):
            nonlocal delayed
            if not delayed:time.sleep(.15);delayed=True
            return original(count)
        connection.recv.side_effect=read
        announcement,writer=os.pipe()
        os.write(writer,b'181\n');os.close(writer)
        server=SimpleNamespace(pid=1234,poll=lambda:None)
        try:
            with tempfile.TemporaryFile() as diagnostic,mock.patch.object(pathlib.Path,'is_socket',return_value=True),mock.patch.object(socket,'socket',return_value=connection):
                self.assertEqual(self.scope['wait_private_x11'](server,announcement,diagnostic,self.report,seconds=2),'181')
        finally:os.close(announcement)
        self.assertGreaterEqual(self.report['displayStartup']['elapsedSeconds'],.15)
        self.assertTrue(self.report['displayStartup']['x11SetupVerified'])

    def test_foreign_pid_or_uid_is_rejected_before_any_setup_or_clipboard_request(self):
        for pid,uid in ((4321,os.geteuid()),(1234,os.geteuid()+1)):
            connection=self.connection(self.reply(),pid,uid)
            with self.subTest(pid=pid,uid=uid),mock.patch.object(pathlib.Path,'is_socket',return_value=True),mock.patch.object(socket,'socket',return_value=connection):
                self.assertFalse(self.scope['x11_setup_ready']('181',1,1234))
            connection.sendall.assert_not_called()
            connection.recv.assert_not_called()

    def test_rejected_truncated_oversized_wrong_protocol_or_wrong_screen_never_becomes_ready(self):
        for reply in (self.reply(accepted=0),self.reply(major=12),self.reply(width=1600),
                      self.reply(units=16385),self.reply()[:12],b''):
            connection=self.connection(reply)
            with self.subTest(reply=reply[:8]),mock.patch.object(pathlib.Path,'is_socket',return_value=True),mock.patch.object(socket,'socket',return_value=connection):
                self.assertFalse(self.scope['x11_setup_ready']('181',1,1234))
        with mock.patch.object(pathlib.Path,'is_socket',return_value=False),mock.patch.object(socket,'socket') as creator:
            self.assertFalse(self.scope['x11_setup_ready']('181',1,1234))
            creator.assert_not_called()

    def test_remaining_stubborn_descendant_is_killed_even_after_leader_exits(self):
        marker=pathlib.Path(self.folder.name)/'unexpected-child-marker'
        emitter=self.emitter('r,w=os.pipe()\npid=os.fork()\nif pid==0:\n os.close(r)\n signal.signal(signal.SIGTERM,signal.SIG_IGN)\n os.write(w,b"ready")\n os.close(w)\n time.sleep(.6)\n open('+repr(str(marker))+',"w").write("not cleaned")\n os._exit(0)\nos.close(w)\nos.read(r,5)\nos.close(r)\nos.write(fd,b"181\\n")\ntime.sleep(60)')
        self.scope['x11_setup_ready']=mock.Mock(return_value=True)
        with self.scope['private_x11_display'](emitter,self.report):pass
        time.sleep(.65)
        self.assertFalse(marker.exists())
        self.assertTrue(self.report['displayCleanup']['forced'])

    def test_cleanup_kill_reaps_leader_and_cannot_mask_the_primary_failure(self):
        self.scope['wait_private_x11']=mock.Mock(return_value='181')
        server=SimpleNamespace(pid=54321,returncode=-9,wait=mock.Mock(side_effect=[subprocess.TimeoutExpired('owned',5),-9]))
        with mock.patch.object(subprocess,'Popen',return_value=server) as popen,mock.patch.object(os,'killpg') as kill:
            with self.scope['private_x11_display']('owned-test-server',self.report):pass
        self.assertTrue(popen.call_args.kwargs['start_new_session'])
        self.assertIn(mock.call(54321,signal.SIGKILL),kill.call_args_list)
        self.assertEqual(server.wait.call_count,2)
        self.assertEqual(self.report['displayCleanup']['status'],'PASS')
        server.wait.side_effect=subprocess.TimeoutExpired('owned',5)
        with mock.patch.object(subprocess,'Popen',return_value=server),mock.patch.object(os,'killpg'):
            with self.assertRaisesRegex(RuntimeError,'original policy failure'):
                with self.scope['private_x11_display']('owned-test-server',self.report):raise RuntimeError('original policy failure')
        self.assertEqual(self.report['displayCleanup']['status'],'FAIL')

    def test_spawn_failure_closes_both_owned_pipe_descriptors(self):
        original=os.pipe
        pairs=[]
        def pipe():
            pair=original();pairs.append(pair);return pair
        with mock.patch.object(os,'pipe',side_effect=pipe),mock.patch.object(subprocess,'Popen',side_effect=OSError('public spawn failure')):
            with self.assertRaisesRegex(OSError,'public spawn failure'):
                with self.scope['private_x11_display']('owned-test-server',self.report):self.fail('must not yield')
        for descriptor in pairs[0]:
            with self.assertRaises(OSError):os.fstat(descriptor)


class WailsInWindowDialogs(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('palette','dialog_panel_bounds','dialog_heading_matches')
        functions=[node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name in names]
        desktop=next(node for node in tree.body if isinstance(node,ast.ClassDef) and node.name=='Desktop')
        methods=[node for node in desktop.body if isinstance(node,ast.FunctionDef) and node.name in ('wait','secret_window','assert_dialog_owner')]
        self.clock=SimpleNamespace(now=0)
        self.clock.monotonic=lambda:self.clock.now
        self.clock.sleep=lambda value:setattr(self.clock,'now',self.clock.now+value)
        self.decoder=mock.Mock(return_value=b'Unlock local wallet\nEnter the requested information to continue.')
        self.report={}
        self.scope={'appearance':{'theme':'light','fontSize':18},'Image':Image,'ImageOps':ImageOps,'io':io,'re':re,
                    'subprocess':SimpleNamespace(check_output=self.decoder,DEVNULL=subprocess.DEVNULL),
                    'time':self.clock,'report':self.report,'owned_application_processes':mock.Mock(return_value=[42,43])}
        exec(compile(ast.Module(body=functions+methods,type_ignores=[]),'in-window-dialogs','exec'),self.scope)
        self.bounds=(80,32,1440,1036)

    def fixture(self,width=680,height=400,dim=True):
        colors=self.scope['palette']()
        blend=lambda color:tuple(round((a+b)/2) for a,b in zip(color,(8,16,24))) if dim else color
        picture=Image.new('RGB',(1600,1100),'black')
        x,y,w,h=self.bounds
        picture.paste(blend(colors['page']),(x,y,x+w,y+h))
        picture.paste(blend(colors['chrome']),(x,y,x+w,y+77))
        picture.paste(blend(colors['surface']),(x,y+h-31,x+w,y+h))
        left=x+(w-width)//2;top=y+(h-height)//2
        ImageDraw.Draw(picture).rounded_rectangle((left,top,left+width-1,top+height-1),radius=10,
                                                  fill=colors['surface'],outline=colors['border'])
        return picture,(left,top,width,height)

    def test_modal_frames_are_measured_inside_the_same_owned_main_window_in_both_themes(self):
        for theme in ('light','dark'):
            self.scope['appearance']['theme']=theme
            for width,height in ((680,320),(760,460),(980,800),(1040,900)):
                with self.subTest(theme=theme,width=width):
                    picture,expected=self.fixture(width,height)
                    self.assertEqual(self.scope['dialog_panel_bounds'](picture,self.bounds),expected)

    def test_public_cards_missing_borders_or_unowned_pixels_never_become_dialogs(self):
        picture,_=self.fixture(dim=False)
        self.assertIsNone(self.scope['dialog_panel_bounds'](picture,self.bounds))
        picture,box=self.fixture()
        left,top,width,height=box
        ImageDraw.Draw(picture).line((left,top+12,left,top+height-12),fill=self.scope['palette']()['surface'])
        with self.assertRaisesRegex(RuntimeError,'without a complete frame'):
            self.scope['dialog_panel_bounds'](picture,self.bounds)
        with self.assertRaisesRegex(RuntimeError,'owned application bounds'):
            self.scope['dialog_panel_bounds'](picture,(80,32,1600,1100))

    def test_wait_resolves_the_actual_dialog_heading_to_its_unchanged_main_window_id(self):
        picture,box=self.fixture()
        desktop=SimpleNamespace(dialog_capture=mock.Mock(return_value=(17,picture,box)))
        self.assertEqual(self.scope['wait'](desktop,'Unlock local wallet',seconds=1),(17,'Unlock local wallet'))
        self.assertEqual(self.report['inWindowDialogs']['Unlock local wallet'],
                         {'window':17,'bounds':list(box),'sameApplicationWindow':True})
        self.decoder.return_value=b'Confirm app password\nEnter the requested information to continue.'
        with self.assertRaisesRegex(RuntimeError,'Expected in-window dialog heading'):
            self.scope['wait'](desktop,'Unlock local wallet',seconds=.2)
        self.assertLess(self.clock.now,.4)

    def test_modal_presence_blocks_artifact_capture_even_without_a_separate_native_window(self):
        desktop=SimpleNamespace(windows=lambda:[(17,'CryptoWallet')],dialog_capture=mock.Mock(return_value=(17,object(),(460,220,680,400))))
        self.assertTrue(self.scope['secret_window'](desktop))
        desktop.dialog_capture.return_value=None
        self.assertFalse(self.scope['secret_window'](desktop))
        desktop.windows=lambda:[(17,'CryptoWallet'),(18,'Unexpected native window')]
        self.assertTrue(self.scope['secret_window'](desktop))

    def test_dialog_owner_requires_one_unchanged_window_pid_and_no_removed_prompt_process(self):
        desktop=SimpleNamespace(_application_window=17,_application_pid=42,
                                window_metadata=mock.Mock(return_value=[{'window':17,'pid':42}]))
        identity=self.scope['assert_dialog_owner'](desktop,17)
        self.assertTrue(identity['sameApplicationProcess'])
        self.assertTrue(identity['removedPromptProcessAbsent'])
        for rows in ([{'window':17,'pid':55}],[{'window':18,'pid':42}],
                     [{'window':17,'pid':42},{'window':18,'pid':42}]):
            desktop.window_metadata.return_value=rows
            with self.subTest(rows=rows),self.assertRaisesRegex(RuntimeError,'same application window and process'):
                self.scope['assert_dialog_owner'](desktop,17)
        desktop.window_metadata.return_value=[{'window':17,'pid':42}]
        self.scope['owned_application_processes'].side_effect=RuntimeError('Application created a removed separate prompt process')
        with self.assertRaisesRegex(RuntimeError,'removed separate prompt process'):
            self.scope['assert_dialog_owner'](desktop,17)


class WailsPrivateStartup(unittest.TestCase):
    def setUp(self):
        tree = ast.parse((ROOT / 'scripts/wails-wallet-test.py').read_text())
        functions = [node for node in tree.body if isinstance(node, ast.FunctionDef)
                     and node.name in ('receive_dialog_state', 'reset_public_clipboard', 'public_copy_feedback', 'request_receive_copy', 'public_rows')]
        desktop = next(node for node in tree.body if isinstance(node, ast.ClassDef) and node.name == 'Desktop')
        functions.append(next(node for node in desktop.body if isinstance(node, ast.FunctionDef) and node.name == 'secret_window'))
        functions.append(next(node for node in desktop.body if isinstance(node, ast.FunctionDef) and node.name == 'park_pointer'))
        self.clock = SimpleNamespace(now=0)
        self.clock.monotonic = lambda: self.clock.now
        self.clock.sleep = lambda seconds: setattr(self.clock, 'now', self.clock.now + seconds)
        ticks = iter(range(1, 10000))
        self.clock.monotonic_ns = lambda: next(ticks)
        self.desktop = SimpleNamespace(windows=mock.Mock(), image=mock.Mock(), park_pointer=mock.Mock(), dialog_capture=mock.Mock(return_value=None), d=object())
        self.click = mock.Mock(side_effect=lambda *_: self.clock.now)
        self.address = '0x1111111111111111111111111111111111111111'
        self.clipboard_value = self.address
        def clipboard(value=None):
            if value is not None:
                self.clipboard_value = value
            return self.clipboard_value
        self.clipboard = mock.Mock(side_effect=clipboard)
        self.status = mock.Mock(return_value='Copy address')
        self.report = {}
        self.scope = {'time': self.clock, 'desktop': self.desktop, 'click': self.click, 'report': self.report,
                      'clipboard': self.clipboard, 'text': self.status,
                      'PrivateWindowVisible': type('PrivateWindowVisible', (RuntimeError,), {})}
        self.desktop.secret_window = lambda: self.scope['secret_window'](self.desktop)
        self.desktop.grab_server = lambda: self.scope['mod'].X.XGrabServer(self.desktop.d)
        self.desktop.ungrab_server = lambda: (self.scope['mod'].X.XUngrabServer(self.desktop.d),
                                               self.scope['mod'].X.XFlush(self.desktop.d))
        exec(compile(ast.Module(body=functions, type_ignores=[]), 'wails-startup-test-helper', 'exec'), self.scope)
        self.main = [(1, 'CryptoWallet · 0.1.1 · mainnet')]
        self.desktop.windows.return_value = self.main

    def sequence(self, *states):
        pending = iter(states)
        last = states[-1]
        def windows():
            nonlocal last
            last = next(pending, last)
            return last
        self.desktop.windows.side_effect = windows

    def complete_copy(self, *_):
        self.clipboard_value = self.address
        self.status.return_value = 'Address copied.'
        return self.clock.now

    def test_direct_copy_returns_a_fresh_write_and_status_without_a_private_prompt(self):
        self.click.side_effect = self.complete_copy
        self.assertEqual(self.scope['request_receive_copy'](seconds=1), self.address)
        self.click.assert_called_once_with('Copy address')
        self.desktop.park_pointer.assert_called_once_with()
        self.desktop.image.assert_not_called()
        self.assertTrue(self.clipboard.call_args_list[0].args[0].startswith('cryptowallet-public-test-sentinel-'))
        self.assertEqual(self.desktop.windows.return_value, self.main)

    def test_old_address_and_success_status_cannot_replace_a_fresh_clipboard_write(self):
        self.status.return_value = 'Address copied.'
        with self.assertRaisesRegex(RuntimeError, 'bounded deadline'):
            self.scope['request_receive_copy'](seconds=1)
        self.assertLess(self.clock.now, 1.1)
        self.assertEqual(self.click.call_args_list, [mock.call('Copy address')] * 2)
        self.assertNotEqual(self.clipboard_value, self.address)
        self.desktop.image.assert_not_called()

    def test_clipboard_write_without_success_status_does_not_claim_copy_success(self):
        self.click.side_effect = lambda *_: (setattr(self, 'clipboard_value', self.address), self.clock.now)[1]
        with self.assertRaisesRegex(RuntimeError, 'bounded deadline'):
            self.scope['request_receive_copy'](seconds=.2)
        self.assertEqual(self.clipboard_value, self.address)
        self.click.assert_called_once_with('Copy address')

    def test_each_request_uses_a_distinct_public_sentinel_and_requires_its_write_ack(self):
        first = self.scope['reset_public_clipboard']()
        second = self.scope['reset_public_clipboard']()
        self.assertNotEqual(first, second)
        self.assertEqual(self.clipboard_value, second)
        self.clipboard.side_effect = None
        self.clipboard.return_value = self.address
        with self.assertRaisesRegex(RuntimeError, 'fresh public sentinel'):
            self.scope['request_receive_copy'](seconds=.2)
        self.click.assert_not_called()

    def test_confirmation_message_cannot_pass_even_with_a_fresh_exact_address_and_success_text(self):
        def copied_with_confirmation(*_):
            self.clipboard_value = self.address
            self.status.return_value = 'Waiting for wallet confirmation… Address copied.'
            return self.clock.now
        self.click.side_effect = copied_with_confirmation
        with self.assertRaisesRegex(RuntimeError, 'incorrectly entered wallet confirmation'):
            self.scope['request_receive_copy'](seconds=1)
        self.assertNotIn('addressCopyTiming', self.report)

    def test_native_clipboard_timing_is_recorded_before_slow_status_ocr_without_a_latency_gate(self):
        sentinel = self.scope['reset_public_clipboard']()
        self.clipboard_value = self.address
        self.clock.now = 10
        timing = {'clickedAt': 9.75}
        def slow_ocr():
            self.clock.now += 5
            return 'Address copied.'
        self.status.side_effect = slow_ocr
        self.assertEqual(self.scope['public_copy_feedback'](sentinel,timing),self.address)
        self.assertEqual(timing['nativeClipboardObservedSeconds'],.25)
        self.assertEqual(timing['feedbackReadSeconds'],5)
        self.assertTrue(timing['walletConfirmationAbsent'])
        self.assertEqual(self.clock.now,15)

    def test_pending_status_keeps_the_first_fresh_native_observation_time(self):
        sentinel = self.scope['reset_public_clipboard']()
        self.clipboard_value = self.address
        timing = {'clickedAt': 0}
        self.clock.now = .4
        self.assertIsNone(self.scope['public_copy_feedback'](sentinel,timing))
        self.clock.now = 3
        self.status.return_value = 'Address copied.'
        self.assertEqual(self.scope['public_copy_feedback'](sentinel,timing),self.address)
        self.assertEqual(timing['nativeClipboardObservedSeconds'],.4)

    def test_feedback_needs_a_nonempty_new_value_and_status_and_checks_private_state_first(self):
        sentinel = self.scope['reset_public_clipboard']()
        self.status.return_value = 'Address copied.'
        for value in ('', sentinel):
            self.clipboard_value = value
            self.assertIsNone(self.scope['public_copy_feedback'](sentinel))
        self.clipboard_value = self.address
        self.status.return_value = 'Could not copy address.'
        self.assertIsNone(self.scope['public_copy_feedback'](sentinel))
        self.status.return_value = 'Address copied.'
        self.assertEqual(self.scope['public_copy_feedback'](sentinel), self.address)
        self.desktop.windows.return_value = self.main + [(2, 'Back up recovery phrase')]
        self.clipboard.reset_mock()
        self.status.reset_mock()
        with self.assertRaises(self.scope['PrivateWindowVisible']):
            self.scope['public_copy_feedback'](sentinel)
        self.clipboard.assert_not_called()
        self.status.assert_not_called()

    def test_unknown_multiple_or_unrequested_private_windows_fail_closed(self):
        for windows in (self.main + [(2, 'cryptowallet')], self.main + [(2, 'Verify receive address')],
                        self.main + [(2, 'Unlock local wallet')],
                        self.main + [(2, 'Verify receive address extra')],
                        self.main + [(2, 'cryptowallet'), (3, 'Verify receive address')]):
            with self.subTest(titles=[title for _, title in windows]):
                self.desktop.windows.side_effect = None
                self.desktop.windows.return_value = windows
                with self.assertRaisesRegex(RuntimeError, 'Unexpected'):
                    self.scope['request_receive_copy'](seconds=1)
        self.click.assert_not_called()
        self.desktop.image.assert_not_called()

    def test_any_private_window_after_the_click_aborts_without_replacement_click_or_pixels(self):
        for title in ('cryptowallet', 'Verify receive address', 'Confirm app password'):
            with self.subTest(title=title):
                self.click.reset_mock()
                self.sequence(self.main, self.main + [(2, title)])
                with self.assertRaisesRegex(RuntimeError, 'Unexpected'):
                    self.scope['request_receive_copy'](seconds=1)
                self.click.assert_called_once_with('Copy address')
        self.desktop.image.assert_not_called()

    def test_only_the_read_only_public_request_can_be_retried_before_any_private_window(self):
        self.sequence(self.main)
        with self.assertRaisesRegex(RuntimeError, 'bounded deadline'):
            self.scope['request_receive_copy'](seconds=1.6)
        self.assertEqual(self.click.call_args_list, [mock.call('Copy address')] * 3)
        self.desktop.image.assert_not_called()

    def test_loading_verified_and_unknown_windows_all_block_public_pixel_capture_and_ocr(self):
        x = SimpleNamespace(**{name: mock.Mock() for name in ('XGrabServer', 'XSync', 'XUngrabServer', 'XFlush')})
        decoder = mock.Mock()
        self.scope.update(mod=SimpleNamespace(X=x), subprocess=SimpleNamespace(check_output=decoder))
        self.desktop.secret_window = lambda: self.scope['secret_window'](self.desktop)
        for title in ('cryptowallet', 'Verify receive address', 'Record recovery phrase', 'Unexpected private title'):
            for contrast in (False, True):
                with self.subTest(title=title, contrast=contrast):
                    self.desktop.windows.return_value = self.main + [(2, title)]
                    with self.assertRaises(self.scope['PrivateWindowVisible']):
                        self.scope['public_rows'](contrast=contrast)
        self.desktop.image.assert_not_called()
        decoder.assert_not_called()
        self.assertEqual(x.XGrabServer.call_count, 8)
        self.assertEqual(x.XUngrabServer.call_count, 8)

    def test_hover_dismissal_moves_only_to_owned_empty_root_without_click_focus_or_pixels(self):
        motion, flush = mock.Mock(), mock.Mock()
        self.scope['mod'] = SimpleNamespace(T=SimpleNamespace(XTestFakeMotionEvent=motion),
                                           X=SimpleNamespace(XFlush=flush))
        self.scope['park_pointer'](self.desktop)
        motion.assert_called_once_with(self.desktop.d, -1, 1590, 1090, 0)
        flush.assert_called_once_with(self.desktop.d)
        self.click.assert_not_called()
        self.desktop.image.assert_not_called()
        self.desktop.windows.assert_not_called()
        self.assertEqual(self.clock.now, .15)


class WailsMainRowCopy(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('address_action_pair','main_row_copy_target','request_main_row_copy','main_row_copy','reveal_main_row_copy','receive_dialog_state','reset_public_clipboard','public_copy_feedback','public_words_position','palette','public_icon_rectangles','account_overview_headers','account_overview_visible','address_phrase_bounds')
        functions=[node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name in names]
        self.folder=tempfile.TemporaryDirectory(prefix='wallet-main-row-')
        self.addCleanup(self.folder.cleanup)
        self.geometry=(80,100,1440,900)
        self.clock=SimpleNamespace(now=0)
        self.clock.monotonic=lambda:self.clock.now
        self.clock.sleep=lambda seconds:setattr(self.clock,'now',self.clock.now+seconds)
        ticks=iter(range(1,10000))
        self.clock.monotonic_ns=lambda:next(ticks)
        self.main=[(1,'CryptoWallet · 0.1.1 · mainnet')]
        self.desktop=SimpleNamespace(windows=mock.Mock(return_value=self.main),
                                     wait=mock.Mock(return_value=self.main[0]),
                                     geometry=mock.Mock(side_effect=lambda window:self.geometry),
                                     focus=mock.Mock(),click=mock.Mock(),accept=mock.Mock(),park_pointer=mock.Mock(),
                                     secret_window=mock.Mock(return_value=False),d=object())
        self.report={}
        self.rows=mock.Mock()
        self.address='0x1111111111111111111111111111111111111111'
        self.clipboard_value=self.address
        def clipboard(value=None):
            if value is not None:self.clipboard_value=value
            return self.clipboard_value
        self.clipboard=mock.Mock(side_effect=clipboard)
        self.status=mock.Mock(return_value='Account group')
        self.scope={'time':self.clock,'re':re,'desktop':self.desktop,'report':self.report,
                    'clipboard':self.clipboard,'text':self.status,
                    'public_rows':self.rows,'appearance':{'theme':'light'},
                    'REPORTS':pathlib.Path(self.folder.name),'args':SimpleNamespace(report_name='owned-row'),
                    'hashlib':hashlib,'stage':mock.Mock(),
                    'PrivateWindowVisible':type('PrivateWindowVisible',(RuntimeError,),{})}
        exec(compile(ast.Module(body=functions,type_ignores=[]),'wails-main-row-copy-helper','exec'),self.scope)

    def row(self,word,x,y,line=1):
        return ['5','1',str(line),'1','1','1',str(x),str(y),'95','14','99',word]

    def overview(self):
        return [*wallet_header_fixture(500,160),self.row('Ethereum',178,552,2)]

    def button_picture(self,button_x=1400,button_y=542,state='enabled',size=34):
        picture=Image.new('RGB',(1600,1100),'white')
        colors=self.scope['palette']()
        fill=colors['button'] if state=='enabled' else colors['disabled']
        border=colors['border'] if state=='enabled' else tuple(round(.45*a+.55*b) for a,b in zip(colors['border'],colors['surface']))
        for left in (button_x,button_x+size+8):
            ImageDraw.Draw(picture).rounded_rectangle((left,button_y,left+size-1,button_y+size-1),radius=7,fill=fill,outline=border)
        return picture

    def test_measures_complete_copy_button_at_hosted_origin_instead_of_window_edge(self):
        picture=self.button_picture()
        point=self.scope['main_row_copy_target'](self.overview(),picture,self.geometry)
        self.assertEqual(point,(1416,558))
        self.assertNotEqual(point,(1465,559))
        self.assertEqual(self.report['mainRowCopy']['controlState'],'enabled')

    def test_copy_selects_the_left_icon_and_qr_selects_the_right_icon_from_the_same_pair(self):
        picture=self.button_picture()
        self.assertEqual(self.scope['main_row_copy_target'](self.overview(),picture,self.geometry),(1416,558))
        self.assertEqual(self.scope['main_row_copy_target'](self.overview(),picture,self.geometry,action='qr'),(1458,558))
        self.assertEqual(self.report['mainRowCopy']['copyButtonCenter'],[1416,558])
        self.assertEqual(self.report['mainRowCopy']['qrButtonCenter'],[1458,558])

    def test_busy_disabled_qr_keeps_the_separate_public_copy_icon_available(self):
        picture=self.button_picture();colors=self.scope['palette']()
        border=tuple(round(.45*a+.55*b) for a,b in zip(colors['border'],colors['surface']))
        ImageDraw.Draw(picture).rounded_rectangle((1442,542,1475,575),radius=7,fill=colors['disabled'],outline=border)
        self.assertEqual(self.scope['main_row_copy_target'](self.overview(),picture,self.geometry),(1416,558))
        self.assertIsNone(self.scope['main_row_copy_target'](self.overview(),picture,self.geometry,action='qr'))
        self.assertEqual(self.report['mainRowCopy']['controlState'],'disabled')

    def test_a_lone_complete_icon_never_authorizes_copy_when_the_pair_is_not_visible(self):
        picture=self.button_picture()
        ImageDraw.Draw(picture).rectangle((1440,530,1485,585),fill='white')
        self.assertIsNone(self.scope['main_row_copy_target'](self.overview(),picture,self.geometry))
        self.desktop.click.assert_not_called()

    def test_new_42_pixel_copy_icon_is_measured_and_disabled_state_is_preserved(self):
        picture=self.button_picture(button_y=538,size=42)
        self.assertEqual(self.scope['main_row_copy_target'](self.overview(),picture,self.geometry),(1420,558))
        disabled=self.button_picture(button_y=538,state='disabled',size=42)
        self.assertIsNone(self.scope['main_row_copy_target'](self.overview(),disabled,self.geometry))
        self.assertEqual(self.report['mainRowCopy']['controlState'],'disabled')

    def test_new_window_offset_and_width_remeasure_actual_row_and_button(self):
        self.geometry=(20,60,1540,950)
        rows=[*wallet_header_fixture(450,100),self.row('Ethereum',118,512,2)]
        picture=self.button_picture(1470,502)
        self.assertEqual(self.scope['main_row_copy_target'](rows,picture,self.geometry),(1486,518))

    def test_disabled_copy_is_observed_as_pending_without_an_enabled_point(self):
        self.assertIsNone(self.scope['main_row_copy_target'](self.overview(),self.button_picture(state='disabled'),self.geometry))
        self.assertEqual(self.report['mainRowCopy']['controlState'],'disabled')

    def test_right_clipping_requires_reveal_and_never_exposes_a_partial_click_target(self):
        picture=self.button_picture(1462)
        ImageDraw.Draw(picture).rectangle((1507,500,1550,600),fill='white')
        self.assertIsNone(self.scope['main_row_copy_target'](self.overview(),picture,self.geometry))
        self.assertEqual(self.report['mainRowCopy']['controlState'],'clipped')

    def test_wrong_public_context_or_wallet_page_is_rejected_before_pixels(self):
        picture=mock.Mock(width=1600,height=1100)
        for rows in ([self.row('Ethereum',178,552)],[self.row('Receive',900,400,3),self.row('address',950,400,3),self.row('Ethereum',178,552)]):
            with self.subTest(rows=rows),self.assertRaisesRegex(RuntimeError,'left the account overview'):
                self.scope['main_row_copy_target'](rows,picture,self.geometry)
        picture.getpixel.assert_not_called()

    def test_other_row_controls_fill_patches_and_ambiguous_buttons_cannot_supply_a_point(self):
        pictures=[self.button_picture(button_y=616),Image.new('RGB',(1600,1100),'white')]
        plain=Image.new('RGB',(1600,1100),'white')
        ImageDraw.Draw(plain).rectangle((1400,542,1433,575),fill=self.scope['palette']()['button'])
        pictures.append(plain)
        multiple=self.button_picture(1360)
        ImageDraw.Draw(multiple).rounded_rectangle((1440,542,1473,575),radius=7,fill=self.scope['palette']()['button'],outline=self.scope['palette']()['border'])
        pictures.append(multiple)
        for picture in pictures:
            with self.subTest(),self.assertRaisesRegex(RuntimeError,'not uniquely identified'):
                self.scope['main_row_copy_target'](self.overview(),picture,self.geometry)

    def test_geometry_drift_is_rejected_before_any_pixel_or_pointer_use(self):
        picture=mock.Mock()
        with self.assertRaisesRegex(RuntimeError,'geometry changed'):
            self.scope['main_row_copy_target'](self.overview(),picture,(0,0,1440,900))
        picture.getpixel.assert_not_called()
        self.desktop.click.assert_not_called()

    def targets(self,*states):
        pending=iter(states)
        last=states[-1]
        def target(*values):
            nonlocal last
            last=next(pending,last)
            self.report.setdefault('mainRowCopy',{}).update(controlState=last,ethereumRow=[178,552,95,14])
            return (1416,558) if last=='enabled' else None
        self.scope['main_row_copy_target']=mock.Mock(side_effect=target)
        self.rows.return_value=(self.overview(),object(),self.geometry)

    def complete_copy(self,*_):
        self.clipboard_value=self.address
        self.status.return_value='Account group Address copied.'

    def test_disabled_control_waits_then_direct_copy_requires_no_private_prompt(self):
        self.targets('disabled','enabled')
        self.desktop.click.side_effect=self.complete_copy
        self.assertEqual(self.scope['request_main_row_copy'](seconds=2),self.address)
        self.desktop.click.assert_called_once_with(1416,558)
        self.assertEqual(self.rows.call_count,3)
        self.assertEqual(self.report['mainRowCopy']['attempts'],1)
        self.assertTrue(self.report['addressCopyTiming'][0]['walletConfirmationAbsent'])
        self.desktop.accept.assert_not_called()

    def test_copy_cannot_succeed_if_its_icon_becomes_disabled_after_the_native_write(self):
        self.targets('enabled','disabled')
        self.desktop.click.side_effect=self.complete_copy
        with self.assertRaisesRegex(RuntimeError,'became unavailable after direct address copy'):
            self.scope['request_main_row_copy'](seconds=1)
        self.desktop.click.assert_called_once_with(1416,558)
        self.assertNotIn('addressCopyTiming',self.report)

    def test_main_copy_rejects_wallet_confirmation_even_when_clipboard_and_status_succeed(self):
        self.targets('enabled')
        def confirmed_copy(*_):
            self.clipboard_value=self.address
            self.status.return_value='Account group Waiting for wallet confirmation… Address copied.'
        self.desktop.click.side_effect=confirmed_copy
        with self.assertRaisesRegex(RuntimeError,'incorrectly entered wallet confirmation'):
            self.scope['request_main_row_copy'](seconds=1)
        self.assertNotIn('addressCopyTiming',self.report)

    def test_disabled_control_cannot_copy_or_claim_success_from_old_clipboard_and_status(self):
        self.targets('disabled')
        self.status.return_value='Account group Address copied.'
        with self.assertRaisesRegex(RuntimeError,'bounded deadline'):
            self.scope['request_main_row_copy'](seconds=.2)
        self.desktop.click.assert_not_called()
        self.assertNotEqual(self.clipboard_value,self.address)

    def test_only_readonly_icon_can_be_retried_before_any_private_window(self):
        self.targets('enabled')
        with self.assertRaisesRegex(RuntimeError,'bounded deadline'):
            self.scope['request_main_row_copy'](seconds=1.6)
        self.assertEqual(self.desktop.click.call_args_list,[mock.call(1416,558)]*3)

    def test_private_or_loading_window_never_permits_public_pixels(self):
        self.targets('enabled')
        for title in ('Unlock local wallet','Verify receive address','cryptowallet'):
            self.desktop.windows.return_value=self.main+[(2,title)]
            with self.subTest(title=title),self.assertRaisesRegex(RuntimeError,'Unexpected'):
                self.scope['request_main_row_copy'](seconds=.2)
        self.rows.assert_not_called()
        self.desktop.click.assert_not_called()
        self.assertEqual(list(pathlib.Path(self.folder.name).iterdir()),[])

    def test_private_window_appearing_after_target_measurement_prevents_input(self):
        self.targets('enabled')
        self.desktop.secret_window.return_value=True
        with self.assertRaises(self.scope['PrivateWindowVisible']):
            self.scope['request_main_row_copy'](seconds=.2)
        self.rows.assert_called_once_with(with_picture=True,with_geometry=True)
        self.desktop.click.assert_not_called()
        self.desktop.accept.assert_not_called()

    def test_copy_feedback_without_both_fresh_write_and_success_status_stays_pending(self):
        for write,status in ((False,True),(True,False)):
            with self.subTest(write=write,status=status):
                self.clock.now=0
                self.desktop.click.reset_mock()
                self.targets('enabled')
                self.status.return_value='Account group Address copied.' if status else 'Account group'
                if write:
                    self.desktop.click.side_effect=lambda *_:setattr(self,'clipboard_value',self.address)
                else:
                    self.desktop.click.side_effect=None
                with self.assertRaisesRegex(RuntimeError,'bounded deadline'):
                    self.scope['request_main_row_copy'](seconds=.2)
                self.desktop.click.assert_called_once_with(1416,558)

    def test_reveal_is_horizontal_only_and_next_capture_rechecks_full_target(self):
        self.targets('clipped','enabled')
        reveal=mock.Mock()
        self.scope['reveal_main_row_copy']=reveal
        self.desktop.click.side_effect=self.complete_copy
        self.assertEqual(self.scope['request_main_row_copy'](seconds=1),self.address)
        reveal.assert_called_once_with(self.geometry)
        self.desktop.click.assert_called_once_with(1416,558)
        self.assertEqual(self.rows.call_count,3)

    def test_actual_reveal_uses_only_owned_horizontal_wheel_and_rejects_private_window(self):
        motion,button,flush=mock.Mock(),mock.Mock(),mock.Mock()
        self.scope['mod']=SimpleNamespace(T=SimpleNamespace(XTestFakeMotionEvent=motion,XTestFakeButtonEvent=button),X=SimpleNamespace(XFlush=flush))
        self.report['mainRowCopy']={'ethereumRow':[178,552,95,14]}
        self.scope['reveal_main_row_copy'](self.geometry)
        self.assertEqual(button.call_args_list,[mock.call(self.desktop.d,7,1,0),mock.call(self.desktop.d,7,0,0)])
        self.desktop.click.assert_not_called()
        self.desktop.secret_window.return_value=True
        with self.assertRaises(self.scope['PrivateWindowVisible']):self.scope['reveal_main_row_copy'](self.geometry)
        self.assertEqual(button.call_count,2)

    def test_exact_fixture_address_is_required_from_the_direct_ack_without_clipboard_reread(self):
        self.scope.update(request_main_row_copy=mock.Mock(return_value=self.address),account_overview_visible=mock.Mock(return_value=True),
                          wait=lambda predicate:predicate())
        self.report['mainRowCopy']={}
        for expected,succeeds in [('0x1111111111111111111111111111111111111111',True),('0x2222222222222222222222222222222222222222',False)]:
            with self.subTest(expected=expected):
                if succeeds:
                    self.scope['passed']=mock.Mock()
                    self.assertEqual(self.scope['main_row_copy'](expected),expected)
                else:
                    with self.assertRaisesRegex(RuntimeError,'independently derived'):
                        self.scope['main_row_copy'](expected)
        self.desktop.accept.assert_not_called()
        self.clipboard.assert_not_called()

    def test_malformed_direct_ack_or_wallet_navigation_cannot_pass_the_main_row_check(self):
        self.scope.update(request_main_row_copy=mock.Mock(),wait=lambda predicate:predicate(),passed=mock.Mock(),account_overview_visible=mock.Mock(return_value=True))
        self.report['mainRowCopy']={}
        for value in ('','0x1111','not-an-address','0x'+'1'*41):
            with self.subTest(value=value):
                self.scope['request_main_row_copy'].return_value=value
                with self.assertRaisesRegex(RuntimeError,'complete Ethereum address'):
                    self.scope['main_row_copy']()
        self.scope['request_main_row_copy'].return_value=self.address
        self.status.return_value='Receive address Send Receive'
        self.scope['account_overview_visible'].return_value=False
        with self.assertRaisesRegex(RuntimeError,'opened a wallet page'):
            self.scope['main_row_copy']()
        self.scope['passed'].assert_not_called()
        self.desktop.accept.assert_not_called()


class WailsPublicKeyboardCopy(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('address_phrase_bounds','receive_address_label','address_selection_target','address_selection_single_line','private_rows','native_copy_shortcut','public_words_position','wallet_page_visible','account_overview_headers','account_overview_visible')
        functions=[node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name in names]
        self.desktop=SimpleNamespace(d=object(),secret_window=mock.Mock(return_value=False))
        self.clock=SimpleNamespace(sleep=mock.Mock(),monotonic=mock.Mock(return_value=100))
        self.events=mock.Mock()
        codes={b'Control_L':37,b'Shift_L':50,b'c':54,b'Insert':118}
        self.keyboard=SimpleNamespace(XStringToKeysym=mock.Mock(side_effect=lambda name:name),
                                      XKeysymToKeycode=mock.Mock(side_effect=lambda _,name:codes.get(name,0)),
                                      XFlush=mock.Mock())
        self.scope={'re':re,'desktop':self.desktop,'time':self.clock,
                    'mod':SimpleNamespace(X=self.keyboard,T=SimpleNamespace(XTestFakeKeyEvent=self.events))}
        exec(compile(ast.Module(body=functions,type_ignores=[]),'wails-public-keyboard-copy','exec'),self.scope)
        self.geometry=(80,100,1440,900)
        self.address='0x1111111111111111111111111111111111111111'

    def word(self,text,x,y,width=90,line=1):
        return ['5','1',str(line),'1','1','1',str(x),str(y),str(width),'18','99',text]

    def rescale_tsv(self,raw,before,after):
        lines=[]
        for line in raw.decode().splitlines():
            cells=line.split('\t')
            if len(cells)==12:
                cells[6:10]=[str(int(value)*after//before) for value in cells[6:10]]
            lines.append('\t'.join(cells))
        return ('\n'.join(lines)+'\n').encode()

    def fixture(self,context):
        if context=='overview':
            labels=[self.word('Account',180,300,line=1),self.word('group',270,300,line=1),
                    *wallet_header_fixture(500,160),self.word('Ethereum',178,552,line=2)]
            top=552
        elif context=='wallet':
            labels=[self.word('Receive',180,490,line=2),self.word('address',275,490,line=2)]
            top=490
        else:
            labels=[self.word('Receive',180,520,line=1),self.word('address',275,520,line=1)]
            top=550
        return labels+[self.word(self.address,500,top,700,line=3)],(850,top+9)

    def target(self,context,rows,geometry,diagnostic=None):
        diagnostic={} if diagnostic is None else diagnostic
        if context in ('overview','wallet'):
            cy=561 if context=='overview' else 499 if context=='wallet' else 529
            diagnostic['copyIcon']=[1300,cy-17,1334,cy+17]
        return self.scope['address_selection_target'](context,rows,geometry,diagnostic)

    def test_icon_geometry_is_required_before_public_address_selection(self):
        rows,_=self.fixture('wallet')
        with self.assertRaisesRegex(RuntimeError,'Copy icon'):
            self.scope['address_selection_target']('wallet',rows,self.geometry)

    def test_selection_targets_the_visible_public_address_in_each_actual_context(self):
        for context in ('overview','wallet','receive'):
            with self.subTest(context=context):
                rows,point=self.fixture(context)
                self.assertEqual(self.target(context,rows,self.geometry),point)
                self.assertEqual(rows[-1][11],self.address)

    def test_receive_dialog_title_cannot_masquerade_as_its_standalone_body_label(self):
        rows,point=self.fixture('receive')
        rows=[self.word('Verify',150,280,70),self.word('receive',230,280,75),self.word('address',315,280,80)]+rows
        self.assertEqual(self.target('receive',rows,self.geometry),point)

    def test_wrong_context_or_an_address_from_another_row_cannot_supply_a_target(self):
        rows,_=self.fixture('overview')
        with self.assertRaisesRegex(RuntimeError,'Unknown public'):
            self.target('password',rows,self.geometry)
        with self.assertRaisesRegex(RuntimeError,'left the wallet'):
            self.target('wallet',rows,self.geometry)
        rows[-1][7]='650'
        with self.assertRaisesRegex(RuntimeError,'not uniquely visible'):
            self.target('overview',rows,self.geometry)
        self.events.assert_not_called()

    def test_split_ocr_prefix_only_locates_selection_and_excludes_the_lower_summary(self):
        rows,point=self.fixture('receive')
        rows[-1][11]=self.address[:8];rows[-1][8]='82'
        rows.append(self.word(self.address,500,650,700,line=4))
        self.assertEqual(self.target('receive',rows,self.geometry),(541,point[1]))
        rows[-2][11]='0x12';rows[-2][8]='35'
        with self.assertRaisesRegex(RuntimeError,'not uniquely visible'):
            self.target('receive',rows,self.geometry)

    def test_ambiguous_address_tokens_clipped_tokens_and_unowned_bounds_are_rejected(self):
        rows,_=self.fixture('overview')
        for extra in (self.word('Ethereum',178,552,line=4),self.word(self.address,510,552,700,line=4)):
            with self.subTest(extra=extra[11]),self.assertRaisesRegex(RuntimeError,'not uniquely visible|ambiguous'):
                self.target('overview',rows+[extra],self.geometry)
        for left in ('70','1000'):
            clipped=[list(row) for row in rows];clipped[-1][6]=left
            with self.subTest(left=left),self.assertRaisesRegex(RuntimeError,'not uniquely visible|clipped'):
                self.target('overview',clipped,self.geometry)
        with self.assertRaisesRegex(RuntimeError,'owned display'):
            self.target('overview',rows,(80,100,1600,1100))
        self.events.assert_not_called()

    def test_separate_zero_x_hex_and_punctuation_chunks_locate_each_public_context(self):
        for context in ('overview','wallet','receive'):
            for chunks in (['0x','73410EA1','FcbE1b8b','CA883762dC56beF46403A469'],
                           ['0','x','73410EA1FcbE1b8bCA883762dC56beF46403A469'],
                           ['(0x73410EA1FcbE1b8bCA883762dC56beF46403A469),'],
                           ['73410EA1FcbE1b8bCA883762dC56beF46403A469']):
                rows,_=self.fixture(context);top=int(rows[-1][7]);rows.pop();left=500
                for chunk in chunks:
                    width=max(10,len(chunk)*10)
                    # Different OCR blocks/lines still represent one visible
                    # code line; the exact OS clipboard is checked separately.
                    rows.append(self.word(chunk,left,top,width,line=len(rows)+1));left+=width+3
                with self.subTest(context=context,chunks=len(chunks)):
                    point=self.target(context,rows,self.geometry)
                    self.assertTrue(500<=point[0]<left)
                    self.assertEqual(point[1],top+9)
        self.events.assert_not_called()

    def test_other_wallet_rows_and_native_balance_cannot_supply_the_fallback(self):
        rows,_=self.fixture('overview');rows[-1][11]='0x';rows[-1][8]='20'
        rows.extend([self.word('73410EA1FcbE1b8bCA883762dC56beF46403A469',525,552,400),
                     self.word('Base',178,616),self.word('0x',500,616,20),self.word('f'*40,525,616,400),
                     self.word('a'*12,325,552,120)])
        self.assertEqual(self.target('overview',rows,self.geometry),(725,561))
        rows=[r for r in rows if not (r[11].startswith('73410'))]
        with self.assertRaisesRegex(RuntimeError,'not uniquely visible'):
            self.target('overview',rows,self.geometry)

    def test_only_exact_short_suffix_at_the_complete_prefix_right_edge_is_retired(self):
        for context in ('overview','wallet','receive'):
            rows,point=self.fixture(context)
            root=rows[-1];top=int(root[7]);right=int(root[6])+int(root[8])
            suffix=self.word(self.address[-6:],right-62,top-2,64,line=20);suffix[9]='22'
            diagnostic={}
            self.assertEqual(self.target(context,rows+[suffix],self.geometry,diagnostic),point)
            self.assertEqual(diagnostic['containedExactSuffixBoxesRetired'],1)
            self.assertNotIn(self.address,json.dumps(diagnostic))
            for kind in ('contradictory','long','left','right','baseline','wide','nonhex','prefix'):
                extra=list(suffix)
                if kind=='contradictory':extra[11]='2'*6
                if kind=='long':extra[11]=self.address[-9:]
                if kind=='left':extra[6]=str(right-100)
                if kind=='right':extra[6]=str(right-60)
                if kind=='baseline':extra[7]=str(top+3)
                if kind=='wide':extra[6]=str(right-400);extra[8]='400'
                if kind=='nonhex':extra[11]='l'*6
                if kind=='prefix':extra=list(root)
                with self.subTest(context=context,kind=kind),self.assertRaisesRegex(RuntimeError,'ambiguous|not uniquely'):
                    self.target(context,rows+[extra],self.geometry)
        self.events.assert_not_called()

    def test_duplicate_headers_labels_and_overlapping_body_boxes_fail_closed(self):
        for context in ('overview','wallet','receive'):
            rows,_=self.fixture(context)
            extra=self.word(self.address[2:],510,int(rows[-1][7]),400,line=20)
            with self.subTest(context=context),self.assertRaisesRegex(RuntimeError,'ambiguous'):
                self.target(context,rows+[extra],self.geometry)
        rows,_=self.fixture('overview')
        for extra in ([self.word('Receive',900,500,75),self.word('address',985,500,80)],
                      [self.word('Ethereum',178,616)],
                      [*wallet_header_fixture(450,160)]):
            with self.subTest(extra=extra[0][11]),self.assertRaisesRegex(RuntimeError,'not uniquely visible|left the account overview'):
                self.target('overview',rows+extra,self.geometry)

    def single_line(self,rows,context='overview',response=None,diagnostic=None):
        diagnostic={} if diagnostic is None else diagnostic
        if not diagnostic:
            try:self.target(context,rows,self.geometry,diagnostic)
            except RuntimeError:pass
        # Original source pixels remain in memory. No expected address is
        # supplied to the retry; this is only a coordinate/decoder fixture.
        picture=Image.new('RGB',(1600,1100),(255,255,255))
        if response is None:
            response='header\n5\t1\t1\t1\t1\t1\t24\t33\t2100\t54\t99\t'+self.address+'\n'
        calls=[]
        def decode(command,**options):
            mode,scale=((7,3),(7,1),(13,1),(7,4))[len(calls)]
            self.assertEqual(command,['tesseract','stdin','stdout','--psm',str(mode),'tsv'])
            self.assertEqual(options['timeout'],20)
            with Image.open(io.BytesIO(options['input'])) as image:
                left,_,right,_=diagnostic['singleLineRetry']['crop']
                self.assertEqual(image.size,((right-left)*scale,40*scale))
            calls.append((mode,scale))
            return self.rescale_tsv(response.encode(),3,scale)
        decoder=mock.Mock(side_effect=decode)
        self.scope.update(io=io,Image=Image,subprocess=SimpleNamespace(check_output=decoder,DEVNULL=subprocess.DEVNULL))
        result=self.scope['address_selection_single_line'](context,rows,self.geometry,diagnostic,picture)
        decoder.assert_called_once()
        self.assertNotIn(self.address,json.dumps(diagnostic))
        return result,diagnostic

    def test_single_line_retry_redecodes_the_captured_row_then_reuses_strict_locator(self):
        rows,point=self.fixture('overview')
        # PSM11 can produce one complete box and overlapping interior/suffix
        # chunks with OCR-confused glyphs. The original locator still rejects
        # them. A separate PSM7 decode must produce one bounded address run.
        extra=[self.word('OOlI11',900,550,90),self.word('111l11I1',1000,550,120)]
        with self.assertRaisesRegex(RuntimeError,'ambiguous'):self.target('overview',rows+extra,self.geometry)
        retried,diagnostic=self.single_line(rows+extra)
        self.assertEqual(self.target('overview',retried,self.geometry),point)
        self.assertEqual(diagnostic['singleLineRetry']['psm'],7)
        self.assertEqual(rows[-1][11],self.address)

    def test_verified_receive_retry_redecodes_the_reported_overlapping_boxes(self):
        from PIL import ImageFont
        geometry=(280,194,1040,712)
        picture=Image.new('RGB',(1600,1100),'white');draw=ImageDraw.Draw(picture)
        font=ImageFont.truetype('/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf',18)
        draw.text((320,567),self.address,font=font,fill=(23,35,53))
        rows=[self.word('Receive',308,521,75),self.word('address',391,521,57),
              self.word(self.address,320,571,460),self.word('111l11',708,569,73)]
        rows[-2][9]='14';rows[-1][9]='21'
        diagnostic={'receiveCaptureWindow':17}
        with self.assertRaisesRegex(RuntimeError,'Overlapping public address'):
            self.target('receive',rows,geometry,diagnostic)
        self.assertEqual(diagnostic['eligibleBoxes'],[[320,571,460,14],[708,569,73,21]])
        self.desktop.dialog_capture=mock.Mock(return_value=(17,picture,geometry))
        self.desktop.assert_dialog_owner=mock.Mock()
        self.desktop.image=mock.Mock(side_effect=AssertionError('retry must reuse the original frame'))
        self.scope.update(io=io,Image=Image,subprocess=subprocess,
                          dialog_heading_matches=mock.Mock(return_value=True))
        retried=self.scope['address_selection_single_line']('receive',rows,geometry,diagnostic,picture)
        self.assertEqual(diagnostic['singleLineRetry']['glyphEnvelope'],[320,569,781,590])
        point=self.target('receive',retried,geometry,diagnostic)
        self.assertTrue(320<=point[0]<=781);self.assertTrue(569<=point[1]<=590)
        self.desktop.assert_dialog_owner.assert_called_once_with(17)
        self.desktop.image.assert_not_called()
        self.assertNotIn(self.address,json.dumps(diagnostic))

    def test_receive_raw_line_retries_actual_nested_single_line_segmentation_without_changing_pixels(self):
        from PIL import ImageFont
        # This deterministic public string reproduces overlapping word boxes
        # in both hosted Tesseract 5.3.4 and local 5.5.0. No expected address
        # enters either decoder or locator; it is checked only afterwards.
        body=hashlib.sha256(b'public-address-fixture-115').hexdigest()[:40]
        casing=hashlib.sha256(b'synthetic-uppercase-115').hexdigest()
        address='0x'+''.join(char.upper() if int(casing[index],16)>7 else char for index,char in enumerate(body))
        geometry=(280,194,1040,712)
        picture=Image.new('RGB',(1600,1100),'white')
        draw=ImageDraw.Draw(picture)
        font=ImageFont.truetype('/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf',18)
        draw.text((320,567),address,font=font,fill=(29,41,56))
        rendered=draw.textbbox((320,567),address,font=font)
        original=picture.tobytes()
        rows=[self.word('Receive',308,521,75),self.word('address',391,521,57),
              self.word(address,320,571,460),self.word('111l11',697,569,83)]
        rows[-2][9]='14';rows[-1][9]='21'
        diagnostic={'receiveCaptureWindow':17}
        with self.assertRaisesRegex(RuntimeError,'Overlapping public address'):
            self.target('receive',rows,geometry,diagnostic)
        self.desktop.dialog_capture=mock.Mock(return_value=(17,picture,geometry))
        self.desktop.assert_dialog_owner=mock.Mock()
        self.desktop.image=mock.Mock(side_effect=AssertionError('retry must reuse the original frame'))
        calls=[]
        def decode(command,**options):
            with Image.open(io.BytesIO(options['input'])) as crop:
                calls.append((command[-2],crop.size))
            return subprocess.check_output(command,**options)
        self.scope.update(io=io,Image=Image,subprocess=SimpleNamespace(check_output=decode,DEVNULL=subprocess.DEVNULL),
                          dialog_heading_matches=mock.Mock(return_value=True))
        retried=self.scope['address_selection_single_line']('receive',rows,geometry,diagnostic,picture)
        self.assertIn(calls,[[('7',(1428,120))],[('7',(1428,120)),('7',(476,40))],
                             [('7',(1428,120)),('7',(476,40)),('13',(476,40))]])
        self.assertEqual(picture.tobytes(),original)
        retry=diagnostic['singleLineRetry']
        if len(calls)>1:
            self.assertEqual([attempt.get('failureCode') for attempt in retry['attempts']],['decoded_separate_runs']*(len(calls)-1)+[None])
            self.assertEqual(retry['scale'],1)
        decoded=[row for row in retried if 558<=int(row[7])<598]
        self.assertEqual(''.join(row[11] for row in decoded),address)
        point=self.target('receive',retried,geometry,diagnostic)
        self.assertTrue(rendered[0]<=point[0]<rendered[2] and rendered[1]<=point[1]<rendered[3])
        self.desktop.image.assert_not_called()
        self.assertNotIn(address,json.dumps(diagnostic))

    def test_receive_final_line_decode_resolves_public_contained_height_artifact_without_changing_pixels(self):
        from PIL import ImageFont
        # This public fixture produces a nested PSM7 suffix and then a PSM13
        # token spanning the entire crop in both Tesseract 5.3.4 and 5.5.0.
        # No failed private frame or expected address is supplied to OCR.
        body=hashlib.sha256(b'public-address-fixture-25').hexdigest()[:40]
        casing=hashlib.sha256(b'synthetic-uppercase-25').hexdigest()
        address='0x'+''.join(char.upper() if int(casing[index],16)>7 else char for index,char in enumerate(body))
        geometry=(280,194,1040,712)
        picture=Image.new('RGB',(1600,1100),'white');draw=ImageDraw.Draw(picture)
        font=ImageFont.truetype('/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf',18)
        draw.text((320,567),address,font=font,fill=(29,41,56))
        rendered=draw.textbbox((320,567),address,font=font);original=picture.tobytes()
        rows=[self.word('Receive',308,521,75),self.word('address',391,521,57),
              self.word(address[:34],320,571,459),self.word(address[-9:],686,569,94)]
        rows[-2][9]='14';rows[-1][9]='21';diagnostic={'receiveCaptureWindow':17}
        with self.assertRaisesRegex(RuntimeError,'Overlapping public address'):
            self.target('receive',rows,geometry,diagnostic)
        self.desktop.dialog_capture=mock.Mock(return_value=(17,picture,geometry))
        self.desktop.assert_dialog_owner=mock.Mock()
        self.desktop.image=mock.Mock(side_effect=AssertionError('retry must reuse the original frame'))
        calls=[]
        def decode(command,**options):
            mode,scale=((7,3),(7,1),(13,1),(7,4))[len(calls)]
            self.assertEqual(command,['tesseract','stdin','stdout','--psm',str(mode),'tsv'])
            with Image.open(io.BytesIO(options['input'])) as supplied:
                expected=picture.crop((312,558,788,598)).resize((476*scale,40*scale),Image.Resampling.LANCZOS)
                self.assertEqual(supplied.tobytes(),expected.tobytes())
            calls.append((mode,scale))
            return subprocess.check_output(command,**options)
        self.scope.update(io=io,Image=Image,subprocess=SimpleNamespace(check_output=decode,DEVNULL=subprocess.DEVNULL),
                          dialog_heading_matches=mock.Mock(return_value=True))
        retried=self.scope['address_selection_single_line']('receive',rows,geometry,diagnostic,picture)
        self.assertIn(calls,[[(7,3)],[(7,3),(7,1)],[(7,3),(7,1),(13,1)],[(7,3),(7,1),(13,1),(7,4)]])
        retry=diagnostic['singleLineRetry']
        if len(calls)==4:
            self.assertEqual([attempt.get('failureCode') for attempt in retry['attempts']],
                             ['decoded_separate_runs','decoded_separate_runs','decoded_glyph_height',None])
        decoded=[row for row in retried if 558<=int(row[7])<598]
        self.assertEqual(''.join(row[11] for row in decoded),address)
        point=self.target('receive',retried,geometry,diagnostic)
        self.assertTrue(rendered[0]<=point[0]<rendered[2] and rendered[1]<=point[1]<rendered[3])
        self.assertEqual(picture.tobytes(),original)
        self.desktop.image.assert_not_called();self.events.assert_not_called()
        self.assertNotIn(address,json.dumps(diagnostic))

    def test_native_decode_resolves_the_actual_guarded_hosted_public_overview_crop(self):
        fixtures=ROOT/'tests/e2e/fixtures'
        metadata=json.loads((fixtures/'public-overview-address.json').read_text())
        raw=(fixtures/'public-overview-address.png').read_bytes()
        self.assertEqual(hashlib.sha256(raw).hexdigest(),metadata['fixtureSHA256'])
        # The literal is independently bound to the exact native-copy digest
        # measured before this hosted locator failure. Never pass it to OCR.
        expected=metadata['expected']
        self.assertEqual(hashlib.sha256(expected.encode()).hexdigest(),metadata['clipboardSHA256'])
        with Image.open(io.BytesIO(raw)) as observed:crop=observed.convert('RGB')
        self.assertEqual(crop.size,(477,40))
        picture=Image.new('RGB',(1600,1100),'white');picture.paste(crop,(863,484))
        original=picture.tobytes();geometry=(80,32,1440,1036)
        headers=wallet_header_fixture(450,160);headers[-2][6]='871';headers[-1][6]='956'
        rows=[self.word('Account',180,300),self.word('group',270,300),*headers,
              self.word('Ethereum',177,497,95),self.word('0x'+'a'*36,871,497,459),self.word('111l',1290,495,42)]
        for row in rows[-3:-1]:row[9]='14'
        rows[-1][9]='22';diagnostic={'copyIcon':[1391,484,1424,525]}
        with self.assertRaisesRegex(RuntimeError,'Overlapping public address'):
            self.scope['address_selection_target']('overview',rows,geometry,diagnostic)
        self.assertEqual(diagnostic['column'],[863,1383]);self.assertEqual(diagnostic['rowCenter'],504)
        self.desktop.image=mock.Mock(side_effect=AssertionError('cannot recapture instead of retrying the original crop'))
        calls=[]
        def decode(command,**options):
            mode,scale=((7,3),(7,1),(13,1),(7,4))[len(calls)]
            self.assertEqual(command,['tesseract','stdin','stdout','--psm',str(mode),'tsv'])
            with Image.open(io.BytesIO(options['input'])) as supplied:
                self.assertEqual(supplied.tobytes(),crop.resize((477*scale,40*scale),Image.Resampling.LANCZOS).tobytes())
            calls.append((mode,scale))
            return subprocess.check_output(command,**options)
        self.scope.update(io=io,Image=Image,subprocess=SimpleNamespace(check_output=decode,DEVNULL=subprocess.DEVNULL))
        retried=self.scope['address_selection_single_line']('overview',rows,geometry,diagnostic,picture)
        self.assertIn(calls,[[(7,3)],[(7,3),(7,1)]])
        if len(calls)==2:
            self.assertEqual([attempt.get('failureCode') for attempt in diagnostic['singleLineRetry']['attempts']],['decoded_separate_runs',None])
        decoded=[row for row in retried if 863<=int(row[6])<1340 and 484<=int(row[7])<524]
        self.assertEqual(''.join(row[11] for row in decoded),expected)
        point=self.scope['address_selection_target']('overview',retried,geometry,diagnostic)
        self.assertTrue(871<=point[0]<1330 and 497<=point[1]<511)
        self.assertEqual(picture.tobytes(),original);self.desktop.image.assert_not_called();self.events.assert_not_called()
        self.assertNotIn(expected,json.dumps(diagnostic))

    def test_native_public_decode_never_hides_raw_bounds_height_lexical_or_duplicate_runs(self):
        def token(value,x=8,y=11,w=700,h=18):
            return '\t'.join(map(str,('5','1','1','1','1','1',x,y,w,h,'99',value)))+'\n'
        primary=('header\n'+token(self.address[:34],24,33,2100,54)+token(self.address[-8:],1800,33,300,54)).encode()
        variants=[('decoded_bounds',token(self.address,-1)),('decoded_bounds',token(self.address,716,11,1)),
                  ('decoded_bounds',token(self.address,w=0)),('decoded_glyph_height',token(self.address,8,0,700,40)),
                  ('decoded_lexical_run',token('not-an-address')),('no_decoded_tokens','')]
        for context in ('overview','wallet'):
            rows,_=self.fixture(context);picture=Image.new('RGB',(1600,1100),'white')
            for code,body in variants:
                diagnostic={};self.target(context,rows,self.geometry,diagnostic)
                decoder=mock.Mock(side_effect=[primary,('header\n'+body).encode(),AssertionError('no third decode')])
                self.scope.update(io=io,Image=Image,subprocess=SimpleNamespace(check_output=decoder,DEVNULL=subprocess.DEVNULL))
                with self.subTest(context=context,code=code),self.assertRaisesRegex(RuntimeError,'bounds|unique address run'):
                    self.scope['address_selection_single_line'](context,rows,self.geometry,diagnostic,picture)
                self.assertEqual(decoder.call_count,2);self.assertEqual(diagnostic['singleLineRetry']['failureCode'],code)
            diagnostic={};self.target(context,rows,self.geometry,diagnostic)
            duplicate=('header\n'+token(self.address)+token('deadbeef',600,11,90)).encode()
            decoder=mock.Mock(side_effect=[primary,duplicate,duplicate,AssertionError('no fourth decode')])
            self.scope['subprocess']=SimpleNamespace(check_output=decoder,DEVNULL=subprocess.DEVNULL)
            with self.assertRaisesRegex(RuntimeError,'unique address run'):
                self.scope['address_selection_single_line'](context,rows,self.geometry,diagnostic,picture)
            self.assertEqual(decoder.call_count,3);self.events.assert_not_called()

    def test_receive_raw_line_keeps_missing_foreign_overlapping_and_escaping_decodes_rejected(self):
        rows,_=self.fixture('receive');picture=Image.new('RGB',(1600,1100),'white')
        self.desktop.dialog_capture=mock.Mock(return_value=(17,picture,self.geometry))
        self.desktop.assert_dialog_owner=mock.Mock()
        def token(value,x=8,y=11,w=700,h=18):
            return '\t'.join(map(str,('5','1','1','1','1','1',x,y,w,h,'99',value)))+'\n'
        # Actual reported failure shape: a wide prefix box plus an interior
        # suffix. It must never be accepted by concatenating their strings.
        primary='header\n'+token(self.address[:34],24,33,2100,54)+token(self.address[-8:],1800,33,300,54)
        variants=[('no_decoded_tokens','header\n'),
                  ('decoded_lexical_run','header\n'+token('not-an-address')),
                  ('decoded_lexical_run','header\n'+token('0x'+'g'*40)),
                  ('decoded_separate_runs','header\n'+token(self.address)+token('deadbeef',600,11,90,18)),
                  ('decoded_separate_runs','header\n'+token('0x11111111',8,11,90,18)+token('deadbeef',450,11,80,18)),
                  ('decoded_separate_runs','header\n'+token('0x11111111',8,1,90,14)+token('deadbeef',100,23,80,14)),
                  ('decoded_bounds','header\n'+token(self.address,716,11,1,18)),
                  ('decoded_bounds','header\n'+token(self.address,-1,11,700,18)),
                  ('decoded_geometry','header\n'+token(self.address,'bad',11,700,18))]
        for code,alternate in variants:
            diagnostic={'receiveCaptureWindow':17};self.target('receive',rows,self.geometry,diagnostic)
            decoder=mock.Mock(side_effect=[primary.encode(),self.rescale_tsv(primary.encode(),3,1),alternate.encode(),AssertionError('no fourth decode')])
            self.scope.update(io=io,Image=Image,dialog_heading_matches=mock.Mock(return_value=True),
                              subprocess=SimpleNamespace(check_output=decoder,DEVNULL=subprocess.DEVNULL))
            with self.subTest(code=code),self.assertRaisesRegex(RuntimeError,'unique address run|bounds|geometry'):
                self.scope['address_selection_single_line']('receive',rows,self.geometry,diagnostic,picture)
            self.assertEqual(decoder.call_count,3)
            self.assertEqual(diagnostic['singleLineRetry']['failureCode'],code)
            self.assertNotIn(self.address,json.dumps(diagnostic))
        # Invalid raw endpoints remain fatal before an alternate decoder can
        # hide the error through scaling or a different OCR segmentation.
        diagnostic={'receiveCaptureWindow':17};self.target('receive',rows,self.geometry,diagnostic)
        decoder=mock.Mock(return_value=('header\n'+token(self.address,2147,33,2,54)).encode())
        self.scope['subprocess']=SimpleNamespace(check_output=decoder,DEVNULL=subprocess.DEVNULL)
        with self.assertRaisesRegex(RuntimeError,'bounds'):
            self.scope['address_selection_single_line']('receive',rows,self.geometry,diagnostic,picture)
        decoder.assert_called_once()
        self.events.assert_not_called()

    def test_receive_final_decode_rejects_raw_escapes_invalid_height_and_ambiguous_runs(self):
        rows,_=self.fixture('receive');picture=Image.new('RGB',(1600,1100),'white')
        self.desktop.dialog_capture=mock.Mock(return_value=(17,picture,self.geometry))
        self.desktop.assert_dialog_owner=mock.Mock()
        def token(value,x=8,y=11,w=700,h=18,scale=1):
            return '\t'.join(map(str,('5','1','1','1','1','1',x*scale,y*scale,w*scale,h*scale,'99',value)))+'\n'
        primary=('header\n'+token(self.address[:34],scale=3)+token(self.address[-8:],600,11,100,18,scale=3)).encode()
        height_artifact=('header\n'+token(self.address)+token(self.address[-8:],600,0,100,40)).encode()
        self.scope.update(io=io,Image=Image,dialog_heading_matches=mock.Mock(return_value=True))
        variants=[('decoded_bounds',token(self.address,-1,11,700,18)),
                  ('decoded_bounds',token(self.address,716,11,1,18)),
                  ('decoded_bounds',token(self.address,8,11,0,18)),
                  ('decoded_bounds',token(self.address,8,0,700,41)),
                  ('decoded_glyph_height',token(self.address,8,0,700,40)),
                  ('decoded_separate_runs',token(self.address)+token('deadbeef',600,11,90,18)),
                  ('no_decoded_tokens',''),('decoded_lexical_run',token('not-an-address'))]
        for code,body in variants:
            diagnostic={'receiveCaptureWindow':17};self.target('receive',rows,self.geometry,diagnostic)
            final='header\n'+'\n'.join('\t'.join(fields[:6]+[str(int(value)*4) for value in fields[6:10]]+fields[10:])
                                       for line in body.splitlines() if len(fields:=line.split('\t'))==12)+'\n'
            decoder=mock.Mock(side_effect=[primary,self.rescale_tsv(primary,3,1),height_artifact,final.encode(),AssertionError('no fifth decode')])
            self.scope['subprocess']=SimpleNamespace(check_output=decoder,DEVNULL=subprocess.DEVNULL)
            with self.subTest(code=code),self.assertRaisesRegex(RuntimeError,'bounds|unique address run'):
                self.scope['address_selection_single_line']('receive',rows,self.geometry,diagnostic,picture)
            self.assertEqual(decoder.call_count,4)
            self.assertEqual(diagnostic['singleLineRetry']['failureCode'],code)
            self.assertNotIn(self.address,json.dumps(diagnostic))
        # An actual raw escape, zero size or bad representation in PSM13 is
        # fatal immediately; a later valid decoder cannot conceal it.
        for bad in (token(self.address,-1),token(self.address,716,11,1,18),token(self.address,w=0)):
            diagnostic={'receiveCaptureWindow':17};self.target('receive',rows,self.geometry,diagnostic)
            decoder=mock.Mock(side_effect=[primary,self.rescale_tsv(primary,3,1),('header\n'+bad).encode(),AssertionError('no fourth decode')])
            self.scope['subprocess']=SimpleNamespace(check_output=decoder,DEVNULL=subprocess.DEVNULL)
            with self.assertRaisesRegex(RuntimeError,'bounds'):
                self.scope['address_selection_single_line']('receive',rows,self.geometry,diagnostic,picture)
            self.assertEqual(decoder.call_count,3)
        self.events.assert_not_called()

    def test_receive_raw_line_shares_the_original_twenty_second_decoder_budget(self):
        rows,_=self.fixture('receive');picture=Image.new('RGB',(1600,1100),'white')
        self.desktop.dialog_capture=mock.Mock(return_value=(17,picture,self.geometry))
        self.desktop.assert_dialog_owner=mock.Mock()
        primary=('header\n5\t1\t1\t1\t1\t1\t24\t33\t2100\t54\t99\t'+self.address[:34]+
                 '\n5\t1\t1\t1\t1\t1\t1800\t33\t300\t54\t99\t'+self.address[-8:]+'\n').encode()
        alternate=('header\n5\t1\t1\t1\t1\t1\t8\t11\t700\t18\t99\t'+self.address+'\n').encode()
        for exhausted in (False,True):
            now=[100];self.clock.monotonic.side_effect=lambda:now[0]
            diagnostic={'receiveCaptureWindow':17};self.target('receive',rows,self.geometry,diagnostic)
            timeouts=[]
            def decode(command,**options):
                timeouts.append(options['timeout'])
                if len(timeouts)==1:now[0]=120 if exhausted else 119;return primary
                return alternate
            self.scope.update(io=io,Image=Image,dialog_heading_matches=mock.Mock(return_value=True),
                              subprocess=SimpleNamespace(check_output=decode,DEVNULL=subprocess.DEVNULL))
            if exhausted:
                with self.assertRaisesRegex(RuntimeError,'decoder deadline'):
                    self.scope['address_selection_single_line']('receive',rows,self.geometry,diagnostic,picture)
                self.assertEqual(timeouts,[20])
            else:
                retried=self.scope['address_selection_single_line']('receive',rows,self.geometry,diagnostic,picture)
                self.assertEqual(self.target('receive',retried,self.geometry),(850,559))
                self.assertEqual(timeouts,[20,1])
        self.events.assert_not_called()

    def test_receive_final_decode_cannot_extend_the_shared_twenty_second_budget(self):
        rows,_=self.fixture('receive');picture=Image.new('RGB',(1600,1100),'white')
        self.desktop.dialog_capture=mock.Mock(return_value=(17,picture,self.geometry))
        self.desktop.assert_dialog_owner=mock.Mock()
        def token(value,x,y,w,h,scale):
            return '\t'.join(map(str,('5','1','1','1','1','1',x*scale,y*scale,w*scale,h*scale,'99',value)))+'\n'
        primary=('header\n'+token(self.address[:34],8,11,700,18,3)+token(self.address[-8:],600,11,100,18,3)).encode()
        second=('header\n'+token(self.address,8,11,700,18,1)+token(self.address[-8:],600,0,100,40,1)).encode()
        final=('header\n'+token(self.address,8,11,700,18,4)).encode()
        for exhausted in (False,True):
            now=[100];self.clock.monotonic.side_effect=lambda:now[0]
            diagnostic={'receiveCaptureWindow':17};self.target('receive',rows,self.geometry,diagnostic)
            timeouts=[]
            def decode(command,**options):
                timeouts.append(options['timeout'])
                if len(timeouts)==1:now[0]=107;return primary
                if len(timeouts)==2:now[0]=109;return self.rescale_tsv(primary,3,1)
                if len(timeouts)==3:now[0]=120 if exhausted else 119;return second
                now[0]+=.75;return final
            self.scope.update(io=io,Image=Image,dialog_heading_matches=mock.Mock(return_value=True),
                              subprocess=SimpleNamespace(check_output=decode,DEVNULL=subprocess.DEVNULL))
            if exhausted:
                with self.assertRaisesRegex(RuntimeError,'decoder deadline'):
                    self.scope['address_selection_single_line']('receive',rows,self.geometry,diagnostic,picture)
                self.assertEqual(timeouts,[20,13,11])
            else:
                retried=self.scope['address_selection_single_line']('receive',rows,self.geometry,diagnostic,picture)
                self.assertEqual(self.target('receive',retried,self.geometry),(850,559))
                self.assertEqual(timeouts,[20,13,11,1]);self.assertEqual(now[0],119.75)
        self.events.assert_not_called()

    def test_receive_retry_rejects_unverified_stale_foreign_and_private_dialogs_before_ocr(self):
        rows,_=self.fixture('receive');base={'receiveCaptureWindow':17}
        self.target('receive',rows,self.geometry,base)
        picture=Image.new('RGB',(1600,1100),'white')
        decoder=mock.Mock(side_effect=AssertionError('invalid dialog must not reach OCR'))
        heading=mock.Mock(return_value=True)
        self.desktop.assert_dialog_owner=mock.Mock()
        self.desktop.dialog_capture=mock.Mock()
        self.scope.update(io=io,Image=Image,dialog_heading_matches=heading,
                          subprocess=SimpleNamespace(check_output=decoder,DEVNULL=subprocess.DEVNULL))
        variants=[('missing_identity',{},(17,picture,self.geometry),[True,True]),
                  ('missing_dialog',base,None,[True,True]),
                  ('foreign_window',base,(18,picture,self.geometry),[True,True]),
                  ('moved_dialog',base,(17,picture,(81,100,1440,900)),[True,True]),
                  ('private_source',base,(17,picture,self.geometry),[False,True]),
                  ('private_current',base,(17,picture,self.geometry),[True,False])]
        for kind,source,observed,matches in variants:
            diagnostic=dict(base);diagnostic.update(source)
            if kind=='missing_identity':diagnostic.pop('receiveCaptureWindow')
            self.desktop.dialog_capture.return_value=observed;heading.side_effect=matches
            with self.subTest(kind=kind),self.assertRaisesRegex(RuntimeError,'public context|verified Receive'):
                self.scope['address_selection_single_line']('receive',rows,self.geometry,diagnostic,picture)
        decoder.assert_not_called()

    def test_receive_retry_rejects_wrong_body_label_and_separate_glyph_runs(self):
        rows,_=self.fixture('receive');picture=Image.new('RGB',(1600,1100),'white')
        self.desktop.dialog_capture=mock.Mock(return_value=(17,picture,self.geometry))
        self.desktop.assert_dialog_owner=mock.Mock()
        decoder=mock.Mock(side_effect=AssertionError('foreign run must not reach OCR'))
        self.scope.update(io=io,Image=Image,dialog_heading_matches=mock.Mock(return_value=True),
                          subprocess=SimpleNamespace(check_output=decoder,DEVNULL=subprocess.DEVNULL))
        base={'receiveCaptureWindow':17};self.target('receive',rows,self.geometry,base)
        wrong=[row for row in rows if row[11] not in ('Receive','address')]
        with self.assertRaisesRegex(RuntimeError,'body label'):
            self.scope['address_selection_single_line']('receive',wrong,self.geometry,dict(base),picture)
        diagnostic=dict(base);diagnostic['eligibleBoxes']=[*base['eligibleBoxes'],[1300,550,40,18]]
        with self.assertRaisesRegex(RuntimeError,'unique address run'):
            self.scope['address_selection_single_line']('receive',rows,self.geometry,diagnostic,picture)
        self.desktop.assert_dialog_owner.side_effect=RuntimeError('foreign application process')
        with self.assertRaisesRegex(RuntimeError,'foreign application'):
            self.scope['address_selection_single_line']('receive',rows,self.geometry,dict(base),picture)
        decoder.assert_not_called()

    def test_immutable_private_rows_binds_pixels_geometry_and_owned_dialog_in_one_capture(self):
        picture=Image.new('RGB',(1600,1100),'white')
        self.desktop.wait=mock.Mock(return_value=(17,'CryptoWallet'))
        self.desktop.focus=mock.Mock();self.desktop.grab_server=mock.Mock();self.desktop.ungrab_server=mock.Mock()
        self.desktop.dialog_capture=mock.Mock(return_value=(17,picture,self.geometry))
        self.desktop.assert_dialog_owner=mock.Mock()
        self.desktop.image=mock.Mock(side_effect=AssertionError('OCR must not capture a later frame'))
        decoder=mock.Mock(return_value=b'header\n5\t1\t1\t1\t1\t1\t24\t33\t2100\t54\t99\t0x11111111\n')
        heading=mock.Mock(return_value=True)
        self.scope.update(io=io,Image=Image,appearance={'theme':'light'},dialog_heading_matches=heading,
                          subprocess=SimpleNamespace(check_output=decoder,DEVNULL=subprocess.DEVNULL))
        rows,captured,geometry,window=self.scope['private_rows']('Verify receive address',with_picture=True)
        self.assertIs(captured,picture);self.assertEqual(geometry,self.geometry);self.assertEqual(window,17)
        self.assertEqual(rows[0][6:10],['8','11','700','18'])
        heading.assert_called_once_with(picture,self.geometry,'Verify receive address')
        self.desktop.assert_dialog_owner.assert_called_once_with(17)
        self.desktop.grab_server.assert_called_once();self.desktop.ungrab_server.assert_called_once()
        self.desktop.image.assert_not_called();decoder.assert_called_once()
        for kind,observed,matches in [('absent',None,True),('foreign',(18,picture,self.geometry),True),
                                     ('private',(17,picture,self.geometry),False)]:
            self.desktop.dialog_capture.return_value=observed;heading.return_value=matches
            decoder.reset_mock();self.desktop.ungrab_server.reset_mock()
            with self.subTest(kind=kind),self.assertRaisesRegex(RuntimeError,'immutable OCR capture'):
                self.scope['private_rows']('Verify receive address',with_picture=True)
            decoder.assert_not_called();self.desktop.ungrab_server.assert_called_once()
    def test_retry_uses_the_whole_eligible_glyph_union_and_excludes_the_field_border(self):
        from PIL import ImageFont
        picture=Image.new('RGB',(1600,1100),'white');draw=ImageDraw.Draw(picture)
        draw.rectangle((140,365,1354,421),outline=(197,207,219))
        font=ImageFont.truetype('/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf',18)
        draw.text((318,381),self.address,font=font,fill=(23,35,53))
        rows=[self.word('Receive',159,385,75),self.word('address',244,385,57),self.word(self.address,318,385,459)]
        for row in rows:row[9]='14'
        rows += [self.word('I',617,383,8),self.word('1'*13,631,385,146)]
        rows[-2][9]='22';rows[-1][9]='14'
        diagnostic={'window':list(self.geometry),'column':[305,1357],'rowCenter':392,
                    'eligibleBoxes':[[318,385,459,14],[617,383,8,22],[631,385,146,14]],'copyIcon':[1365,379,1406,420]}
        self.scope.update(io=io,Image=Image,subprocess=subprocess)
        self.desktop.image=mock.Mock(side_effect=AssertionError('retry must not capture a different frame'))
        retried=self.scope['address_selection_single_line']('wallet',rows,self.geometry,diagnostic,picture)
        self.assertEqual(diagnostic['singleLineRetry']['glyphEnvelope'],[318,383,777,405])
        self.assertEqual(diagnostic['singleLineRetry']['crop'],[310,372,785,412])
        self.assertLess(diagnostic['singleLineRetry']['crop'][2],1354)
        point=self.scope['address_selection_target']('wallet',retried,self.geometry,diagnostic)
        self.assertTrue(318<=point[0]<=777);self.assertTrue(385<=point[1]<=405)
        self.desktop.image.assert_not_called();self.assertNotIn(self.address,json.dumps(diagnostic))
    def test_retry_rejects_missing_disjoint_out_of_column_or_private_glyph_evidence_before_ocr(self):
        rows,_=self.fixture('overview');base={};self.target('overview',rows,self.geometry,base)
        decoder=mock.Mock(side_effect=AssertionError('invalid envelope must not reach OCR'))
        self.scope.update(io=io,Image=Image,subprocess=SimpleNamespace(check_output=decoder,DEVNULL=subprocess.DEVNULL))
        variants=[('missing_glyphs',{'eligibleBoxes':[]}),
                  ('separate_glyph_runs',{'eligibleBoxes':[*base['eligibleBoxes'],[1250,552,30,18]]}),
                  ('invalid_glyph_bounds',{'eligibleBoxes':[[1300,552,100,18]]}),
                  ('invalid_column',{'column':[]})]
        for code,change in variants:
            diagnostic=dict(base);diagnostic.update(change)
            with self.subTest(code=code),self.assertRaises(RuntimeError):
                self.scope['address_selection_single_line']('overview',rows,self.geometry,diagnostic,Image.new('RGB',(1600,1100)))
            self.assertEqual(diagnostic['singleLineRetry']['failureCode'],code)
        self.desktop.secret_window.return_value=True
        diagnostic=dict(base)
        with self.assertRaisesRegex(RuntimeError,'public window'):
            self.scope['address_selection_single_line']('overview',rows,self.geometry,diagnostic,Image.new('RGB',(1600,1100)))
        self.assertEqual(diagnostic['singleLineRetry']['failureCode'],'private_window');decoder.assert_not_called()
    def test_retry_records_numeric_decoded_failure_details_without_retaining_ocr_text(self):
        rows,_=self.fixture('overview');diagnostic={};self.target('overview',rows,self.geometry,diagnostic)
        response='header\n5\t1\t1\t1\t1\t1\t24\t33\t2100\t54\t99\t'+'g'*42+'\n'
        with self.assertRaisesRegex(RuntimeError,'unique address run'):
            self.single_line(rows,response=response,diagnostic=diagnostic)
        retry=diagnostic['singleLineRetry']
        self.assertEqual(retry['failureCode'],'decoded_lexical_run');self.assertEqual(retry['runLength'],42)
        self.assertEqual(retry['decodedBoxes'],[{'box':[500,552,700,18],'length':42}])
        self.assertNotIn('g'*42,json.dumps(diagnostic))
    def test_wallet_icon_and_text_locators_share_the_same_immutable_public_capture(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        function=next(node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name=='selected_address_copy')
        captured=Image.new('RGB',(1600,1100));rows,_=self.fixture('wallet')
        fresh=mock.Mock(side_effect=AssertionError('must not take a fresh public picture'))
        def measured(observed_rows,picture,geometry):
            self.assertIs(observed_rows,rows);self.assertIs(picture,captured);self.assertEqual(geometry,self.geometry)
            raise RuntimeError('same-frame locator observed')
        scope=dict(self.scope);scope.update(stage=mock.Mock(),reset_public_clipboard=lambda:'sentinel',clipboard=lambda *args,**kwargs:'sentinel',
            public_rows=lambda **kwargs:(rows,captured,self.geometry),public_picture=fresh,address_icon_target=measured,
            desktop=SimpleNamespace(wait=lambda *args:(17,'CryptoWallet')))
        exec(compile(ast.Module(body=[function],type_ignores=[]),'same-frame-address-caller','exec'),scope)
        with self.assertRaisesRegex(RuntimeError,'same-frame locator observed'):scope['selected_address_copy']('wallet',self.address)
        fresh.assert_not_called()

    def test_overview_copy_icon_bounds_the_address_column_and_retry(self):
        rows,point=self.fixture('overview')
        # target() normally injects the fixture icon. Exercise the real helper
        # with the hosted icon's inner position, rather than a window offset.
        diagnostic={'copyIcon':[1250,544,1292,578]}
        self.assertEqual(self.scope['address_selection_target']('overview',rows,self.geometry,diagnostic),point)
        self.assertEqual(diagnostic['column'],[492,1242])
        response='header\n5\t1\t1\t1\t1\t1\t24\t33\t2100\t54\t99\t'+self.address+'\n'
        retried,diagnostic=self.single_line(rows,response=response,diagnostic=diagnostic)
        self.assertEqual(diagnostic['singleLineRetry']['crop'][2],1208)
        self.assertLess(diagnostic['singleLineRetry']['crop'][2],diagnostic['column'][1])
        self.assertEqual(self.scope['address_selection_target']('overview',retried,self.geometry,diagnostic),point)
        missing={}
        with self.assertRaisesRegex(RuntimeError,'Copy icon'):
            self.scope['address_selection_target']('overview',rows,self.geometry,missing)
        bad={'copyIcon':[1250,610,1292,652]}
        with self.assertRaisesRegex(RuntimeError,'Copy icon'):
            self.scope['address_selection_target']('overview',rows,self.geometry,bad)

    def test_single_line_retry_accepts_adjacent_lossless_chunks_and_hex_lookalikes(self):
        rows,_=self.fixture('overview')
        for tokens in (['0x','73410EA1','FcbE1b8b','CA883762dC56beF46403A469'],
                       ['0','x','73410EA1FcbE1b8bCA883762dC56beF46403A469'],
                       ['Ox734IOEA1FcbE1b8bCA883762dC56beF464O3A469']):
            left=24;lines=[]
            for token in tokens:
                width=max(15,len(token)*30)
                lines.append('5\t1\t1\t1\t1\t1\t'+str(left)+'\t33\t'+str(width)+'\t54\t99\t'+token)
                left+=width+9
            with self.subTest(chunks=len(tokens)):
                retried,diagnostic=self.single_line(rows,response='header\n'+'\n'.join(lines)+'\n')
                point=self.target('overview',retried,self.geometry,diagnostic)
                self.assertTrue(500<=point[0]<1200)
                self.assertEqual(diagnostic['singleLineRetry']['adjacentTokenCount'],len(tokens))
                self.assertNotIn('73410EA1',json.dumps(diagnostic))

    def test_single_line_retry_rejects_overlapping_distant_and_different_baseline_chunks(self):
        rows,_=self.fixture('overview')
        prefix='5\t1\t1\t1\t1\t1\t24\t33\t90\t54\t99\t0x1\n'
        for x,y in ((100,33),(500,33),(123,66)):
            response='header\n'+prefix+'5\t1\t1\t1\t1\t1\t'+str(x)+'\t'+str(y)+'\t90\t54\t99\taaaaaaaa\n'
            with self.subTest(x=x,y=y),self.assertRaisesRegex(RuntimeError,'unique address run'):
                self.single_line(rows,response=response)

    def test_single_line_retry_does_not_accept_missing_foreign_or_duplicate_prefixes(self):
        rows,_=self.fixture('overview')
        for tokens in ([],['0x12'],['not-an-address'],[self.address,self.address],['0x'+'g'*40]):
            response='header\n'+''.join('5\t1\t1\t1\t1\t1\t24\t33\t2100\t54\t99\t'+token+'\n' for token in tokens)
            with self.subTest(tokens=len(tokens)),self.assertRaisesRegex(RuntimeError,'unique address run'):
                self.single_line(rows,response=response)

    def test_single_line_retry_rejects_changed_window_private_context_and_clipped_tokens(self):
        rows,_=self.fixture('overview');diagnostic={};self.target('overview',rows,self.geometry,diagnostic)
        self.scope.update(io=io,Image=Image,subprocess=SimpleNamespace(check_output=mock.Mock(side_effect=AssertionError('decoder must not run')),DEVNULL=subprocess.DEVNULL))
        for context,change in (('receive',{}),('overview',{'window':[1,2,3,4]}),('overview',{'column':[20,1700]}),('overview',{'rowCenter':100})):
            bad=dict(diagnostic);bad.update(change)
            with self.subTest(context=context,change=change),self.assertRaisesRegex(RuntimeError,'bounds|context|window'):
                self.scope['address_selection_single_line'](context,rows,self.geometry,bad,Image.new('RGB',(1600,1100)))
        response='header\n5\t1\t1\t1\t1\t1\t-3\t33\t2100\t54\t99\t'+self.address+'\n'
        with self.assertRaisesRegex(RuntimeError,'bounds'):
            self.single_line(rows,response=response)

    def test_chunk_fallback_cannot_cross_address_column_or_copy_button(self):
        for context in ('overview','wallet','receive'):
            rows,_=self.fixture(context);top=int(rows[-1][7]);rows.pop()
            for left,width in ((480,60),(1450,150)) if context=='overview' else ((70,80),(1450,120)) if context=='receive' else ((70,80),(1250,120)):
                candidate=rows+[self.word('0x',500,top,20),self.word('a'*12,left,top,width)]
                with self.subTest(context=context,left=left),self.assertRaisesRegex(RuntimeError,'clipped|not uniquely visible'):
                    self.target(context,candidate,self.geometry)

    def test_fallback_reports_numeric_geometry_without_retaining_ocr_values(self):
        rows,_=self.fixture('overview');rows[-1][11]='0x';rows[-1][8]='20'
        rows.append(self.word('a'*40,525,552,400))
        diagnostic={}
        point=self.target('overview',rows,self.geometry,diagnostic)
        self.assertEqual(point,(725,561))
        self.assertEqual(diagnostic['prefixCandidates'],0)
        self.assertEqual(diagnostic['fallbackCandidates'],1)
        self.assertNotIn('a'*40,json.dumps(diagnostic))
        self.assertEqual(diagnostic['column'],[492,1292])

    def test_ocr_spelling_never_proves_content_but_unique_anchored_geometry_can_locate_it(self):
        for context in ('overview','wallet','receive'):
            for value in ('0x73_410EA1FcbE1b8bCA883762dC56beF46403A469',
                          'Ox73410EA1FcbE1b8bCA883762dC56beF46403A4é9',
                          '0x73410EA1FcbE1b8bCA883762dC56beF4 6403A469'):
                rows,point=self.fixture(context);rows[-1][11]=value;diagnostic={}
                with self.subTest(context=context,value=value):
                    self.assertEqual(self.target(context,rows,self.geometry,diagnostic),point)
                    self.assertEqual(diagnostic['geometricCandidates'],1)
                    self.assertNotIn(value,json.dumps(diagnostic))
        self.events.assert_not_called()

    def test_geometric_fallback_rejects_separate_wide_runs_and_clipped_nonhex_text(self):
        for context in ('overview','wallet','receive'):
            rows,_=self.fixture(context);top=int(rows[-1][7]);rows[-1][11]='0x73_410';rows[-1][8]='150'
            extra=self.word('FcbE1_b8b',900,top,150,line=20)
            with self.subTest(context=context),self.assertRaisesRegex(RuntimeError,'not uniquely visible'):
                self.target(context,rows+[extra],self.geometry)
            rows[-1][6]='1450';rows[-1][8]='150'
            with self.subTest(context=context),self.assertRaisesRegex(RuntimeError,'clipped|not uniquely visible'):
                self.target(context,rows,self.geometry)
        self.events.assert_not_called()

    def test_supported_native_shortcuts_release_all_keys_in_reverse_order(self):
        for shortcut,codes in (('Ctrl+C',(37,54)),('Ctrl+Shift+C',(37,50,54)),('Ctrl+Insert',(37,118))):
            with self.subTest(shortcut=shortcut):
                self.events.reset_mock();self.keyboard.XFlush.reset_mock()
                self.scope['native_copy_shortcut'](shortcut)
                self.assertEqual(self.events.call_args_list,
                                 [mock.call(self.desktop.d,code,1,0) for code in codes]+
                                 [mock.call(self.desktop.d,code,0,0) for code in reversed(codes)])
                self.keyboard.XFlush.assert_called_once_with(self.desktop.d)

    def test_unsupported_or_unmapped_shortcuts_never_send_partial_key_input(self):
        with self.assertRaisesRegex(RuntimeError,'Unsupported public'):
            self.scope['native_copy_shortcut']('Ctrl+V')
        self.keyboard.XStringToKeysym.assert_not_called()
        self.keyboard.XKeysymToKeycode.side_effect=lambda _,name:0 if name==b'Insert' else 37
        with self.assertRaisesRegex(RuntimeError,'lacks a required copy key'):
            self.scope['native_copy_shortcut']('Ctrl+Insert')
        self.events.assert_not_called()
        self.keyboard.XFlush.assert_not_called()

    def test_failed_key_press_still_releases_already_pressed_modifiers(self):
        def inject(_,code,pressed,__):
            if code==50 and pressed:raise RuntimeError('owned test key injection failed')
        self.events.side_effect=inject
        with self.assertRaisesRegex(RuntimeError,'owned test key injection failed'):
            self.scope['native_copy_shortcut']('Ctrl+Shift+C')
        self.assertEqual(self.events.call_args_list,[mock.call(self.desktop.d,37,1,0),
                                                    mock.call(self.desktop.d,50,1,0),
                                                    mock.call(self.desktop.d,37,0,0)])
        self.keyboard.XFlush.assert_called_once_with(self.desktop.d)


class WailsAddressRetryPublication(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        function=next(node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name=='retain_address_retry_failure')
        self.folder=tempfile.TemporaryDirectory(prefix='wallet-public-line-');self.addCleanup(self.folder.cleanup)
        self.root=pathlib.Path(self.folder.name);self.geometry=(80,100,1440,900)
        self.desktop=SimpleNamespace(secret_window=mock.Mock(return_value=False),geometry=mock.Mock(return_value=self.geometry),
                                     assert_dialog_owner=mock.Mock(),image=mock.Mock(side_effect=AssertionError('must retain immutable input only')))
        self.scope={'REPORTS':self.root,'args':SimpleNamespace(report_name='owned'),'desktop':self.desktop,'hashlib':hashlib}
        exec(compile(ast.Module(body=[function],type_ignores=[]),'public-line-publication','exec'),self.scope)
        self.picture=Image.new('RGB',(1600,1100),'white');self.retry={'crop':[310,372,785,412],'capturedPixelsOnly':True}
    def publish(self,context='wallet',picture=None):
        self.scope['retain_address_retry_failure'](context,17,self.geometry,picture or self.picture,self.retry)
    def test_only_same_owned_public_frame_is_atomically_published_after_both_checks(self):
        self.publish();capture=self.retry['publicFailureCapture'];path=self.root/capture['artifact']
        self.assertTrue(capture['immutableFrame']);self.assertEqual(capture['sha256'],hashlib.sha256(path.read_bytes()).hexdigest())
        with Image.open(path) as image:self.assertEqual(image.size,(475,40))
        self.assertEqual(self.desktop.assert_dialog_owner.call_count,2);self.assertEqual(self.desktop.secret_window.call_count,2)
        self.desktop.image.assert_not_called();self.assertEqual(list(self.root.glob('*.tmp')),[])
    def test_private_before_or_after_write_never_leaves_a_publication(self):
        for states in ([True],[False,True]):
            self.desktop.secret_window.side_effect=states
            self.publish();self.assertFalse(self.retry['publicFailureCapture']['retained']);self.assertEqual(list(self.root.iterdir()),[])
    def test_changed_geometry_or_owner_after_write_removes_the_temporary_image(self):
        self.desktop.geometry.side_effect=[self.geometry,(81,100,1440,900)]
        self.publish();self.assertFalse(self.retry['publicFailureCapture']['retained']);self.assertEqual(list(self.root.iterdir()),[])
        self.desktop.geometry.side_effect=None;self.desktop.geometry.return_value=self.geometry
        self.desktop.assert_dialog_owner.side_effect=[None,RuntimeError('SYNTHETIC-OWNER-DETAIL')]
        self.publish();self.assertFalse(self.retry['publicFailureCapture']['retained']);self.assertEqual(list(self.root.iterdir()),[])
        self.assertNotIn('SYNTHETIC-OWNER-DETAIL',json.dumps(self.retry))
    def test_receive_context_unknown_crop_and_outside_owner_bounds_never_write(self):
        self.publish('receive');self.assertEqual(list(self.root.iterdir()),[]);self.desktop.secret_window.assert_not_called()
        for bounds in ([],[0,0,1700,50],[10,372,785,412]):
            self.retry['crop']=bounds;self.publish();self.assertFalse(self.retry['publicFailureCapture']['retained'])
            self.assertEqual(list(self.root.iterdir()),[])
    def test_partial_image_write_failure_is_cleaned_up_without_exception_details(self):
        def write(path,**kwargs):path.write_bytes(b'partial');raise OSError('SYNTHETIC-WRITE-DETAIL')
        broken=SimpleNamespace(mode='RGB',width=1600,height=1100,crop=lambda bounds:SimpleNamespace(save=write))
        self.publish(picture=broken);self.assertFalse(self.retry['publicFailureCapture']['retained']);self.assertEqual(list(self.root.iterdir()),[])
        self.assertNotIn('SYNTHETIC-WRITE-DETAIL',json.dumps(self.retry))
    def test_current_ui_collection_includes_receive_and_publication_privacy_guards(self):
        tree=ast.parse((ROOT/'scripts/desktop-startup-test.py').read_text())
        function=next(node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name=='load_tests')
        scope=dict(globals());scope['CURRENT_UI']=True
        exec(compile(ast.Module(body=[function],type_ignores=[]),'current-ui-privacy-collection','exec'),scope)
        suite=scope['load_tests'](unittest.TestLoader(),None,None)
        def cases(suite):
            for item in suite:
                if isinstance(item,unittest.TestSuite):yield from cases(item)
                else:yield item
        collected=list(cases(suite))
        for kind in (WailsAddressRetryPublication,WailsReceiveQR):
            self.assertEqual(sum(isinstance(case,kind) for case in collected),unittest.TestLoader().loadTestsFromTestCase(kind).countTestCases())

class WailsNearTokenPresentation(unittest.TestCase):
    def setUp(self):
        self.tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('near_native_token_row','wait_near_token_import_failure','public_words_position')
        functions=[node for node in self.tree.body if isinstance(node,ast.FunctionDef) and node.name in names]
        self.clock=SimpleNamespace(now=0)
        self.clock.monotonic=lambda:self.clock.now
        self.clock.sleep=lambda seconds:setattr(self.clock,'now',self.clock.now+seconds)
        self.desktop=SimpleNamespace(secret_window=mock.Mock(return_value=False),
                                     dialog_title=mock.Mock(return_value=False),
                                     wait=mock.Mock(return_value=(17,'CryptoWallet')),
                                     focus=mock.Mock(),key=mock.Mock())
        self.status=mock.Mock(return_value=False)
        self.visible=mock.Mock(return_value='NEAR mainnet · NEAR')
        self.scope={'time':self.clock,'desktop':self.desktop,'app':None,'text':self.visible,
                    'public_status_contains':self.status,'acknowledge_error':mock.Mock()}
        exec(compile(ast.Module(body=functions,type_ignores=[]),'near-token-public-observation','exec'),self.scope)
        self.bounds=(80,32,1440,1036)

    def words(self,text,x,y,line):
        return [['5','1',str(line),'1','1',str(index),str(x+60*index),str(y),'50','18','99',word]
                for index,word in enumerate(text.split())]

    def native_table(self):
        return (self.words('Assets on NEAR mainnet',130,500,1)
                +self.words('Token',130,550,2)+self.words('Balance',700,550,2)+self.words('Decimals',1100,550,2)
                +self.words('NEAR',140,600,3)+self.words('Unknown',700,600,3)+self.words('24',1100,600,3)
                +self.words('Track new token',130,690,4))

    def test_native_row_requires_exact_near_table_columns_and_its_own_unknown_balance(self):
        self.assertEqual(self.scope['near_native_token_row'](self.native_table(),self.bounds),609)
        for word in ('Token','Balance','Decimals','Unknown'):
            rows=[row for row in self.native_table() if row[11]!=word]
            with self.subTest(word=word):self.assertIsNone(self.scope['near_native_token_row'](rows,self.bounds))
        rows=self.native_table()
        next(row for row in rows if row[11]=='Unknown')[7]='640'
        self.assertIsNone(self.scope['near_native_token_row'](rows,self.bounds))

    def test_tall_one_pixel_adjacent_button_outline_is_not_a_second_token_symbol(self):
        rows=self.native_table()
        border=self.words('|',447,680,5)[0];border[8]='1';border[9]='38'
        self.assertEqual(self.scope['near_native_token_row'](rows+[border],self.bounds),609)

    def test_wrong_network_extra_token_or_split_columns_cannot_pass_native_only_observation(self):
        wrong=self.native_table()
        next(row for row in wrong if row[11]=='mainnet')[11]='testnet'
        split=self.native_table()
        next(row for row in split if row[11]=='Balance')[7]='570'
        extra=self.native_table()+self.words('SPAM',140,645,5)+self.words('Unknown',700,645,5)
        for rows in (wrong,split,extra):
            with self.subTest(rows=rows):self.assertIsNone(self.scope['near_native_token_row'](rows,self.bounds))

    def test_top_tab_labels_or_out_of_bounds_text_cannot_supply_the_native_row(self):
        rows=[row for row in self.native_table() if row[11]!='NEAR' or int(row[7])!=600]
        rows+=self.words('NEAR',140,95,10)+self.words('NEAR',1540,600,11)
        self.assertIsNone(self.scope['near_native_token_row'](rows,self.bounds))
        for bounds in ((-1,0,1440,900),(80,32,1600,1036),(80,32,1440,1200)):
            with self.subTest(bounds=bounds),self.assertRaisesRegex(RuntimeError,'owned display'):
                self.scope['near_native_token_row'](self.native_table(),bounds)

    def test_real_metadata_failure_needs_explicit_error_instead_of_busy_completed_or_old_status(self):
        self.desktop.dialog_title.side_effect=[False,False,True]
        self.scope['wait_near_token_import_failure'](seconds=1)
        self.assertEqual(self.desktop.dialog_title.call_args_list,[mock.call('Operation failed')]*3)
        self.scope['acknowledge_error'].assert_called_once_with(('NETWORK_UNAVAILABLE',),'Checking token contract',('could not be reached',))
        self.desktop.key.assert_not_called()
        self.status.assert_not_called()
        self.desktop.dialog_title.side_effect=None
        self.desktop.dialog_title.return_value=False
        self.visible.return_value='Request completed. Waiting for wallet confirmation…'
        with self.assertRaisesRegex(RuntimeError,'bounded deadline'):
            self.scope['wait_near_token_import_failure'](seconds=.3)

    def test_unexpected_dialog_is_cancelled_in_owned_main_window_without_reading_or_accepting(self):
        self.desktop.secret_window.return_value=True
        with self.assertRaisesRegex(RuntimeError,'unexpectedly requested a dialog; cancelled'):
            self.scope['wait_near_token_import_failure'](seconds=1)
        self.desktop.focus.assert_called_once_with(17)
        self.desktop.key.assert_called_once_with('Escape')
        self.visible.assert_not_called()
        self.status.assert_not_called()

    def test_prepared_operation_or_exited_app_cannot_be_counted_as_metadata_failure(self):
        self.status.return_value=True
        for visible in ('Prepared payment','Original prepared token registration'):
            self.visible.return_value=visible
            with self.subTest(visible=visible),self.assertRaisesRegex(RuntimeError,'prepared a payment or registration'):
                self.scope['wait_near_token_import_failure'](seconds=1)
        self.status.assert_not_called()
        self.scope['app']=SimpleNamespace(poll=lambda:23)
        with self.assertRaisesRegex(RuntimeError,'exited'):
            self.scope['wait_near_token_import_failure'](seconds=1)

    def actual_parser_and_targeted_route(self):
        nodes=[]
        for node in self.tree.body:
            if isinstance(node,ast.Assign) and any(isinstance(target,ast.Name) and target.id in ('parser','mode') for target in node.targets):
                nodes.append(node)
            elif isinstance(node,ast.Expr) and isinstance(node.value,ast.Call) and isinstance(node.value.func,ast.Attribute) and isinstance(node.value.func.value,ast.Name) and node.value.func.value.id in ('parser','mode'):
                nodes.append(node)
        scope={'argparse':argparse,'pathlib':pathlib,'ROOT':ROOT,'__doc__':'Owned test-mode routing'}
        exec(compile(ast.Module(body=nodes,type_ignores=[]),'actual-wallet-acceptance-arguments','exec'),scope)
        routes=[node.test for node in ast.walk(self.tree) if isinstance(node,ast.If) and isinstance(node.test,ast.BoolOp)
                and any(isinstance(item,ast.Attribute) and item.attr=='near_tokens_only' for item in node.test.values)
                and any(isinstance(item,ast.Attribute) and item.attr=='quick_import' for item in node.test.values)]
        self.assertEqual(len(routes),1)
        return scope['parser'],compile(ast.Expression(routes[0]),'actual-targeted-fixture-route','eval')

    def test_all_explicit_targeted_modes_keep_their_fixture_route_and_default_keeps_full_recovery(self):
        parser,route=self.actual_parser_and_targeted_route()
        self.assertFalse(eval(route,{'args':parser.parse_args([])}))
        for flag in ('--quick-import','--staking-only','--tokens-only','--near-tokens-only','--history-layout-only','--arbitrum-copy-only','--appearance-only','--main-row-copy-only','--recovery-layout-only','--clipboard-only'):
            with self.subTest(flag=flag):self.assertTrue(eval(route,{'args':parser.parse_args([flag])}))

    def test_near_token_mode_cannot_silently_combine_with_another_acceptance_mode(self):
        parser,_=self.actual_parser_and_targeted_route()
        for flag in ('--tokens-only','--staking-only','--clipboard-only','--account-layout-only'):
            with self.subTest(flag=flag),contextlib.redirect_stderr(io.StringIO()),self.assertRaises(SystemExit):
                parser.parse_args(['--near-tokens-only',flag])


class WailsNearNavigation(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('near_navigation_state','near_section_targets','wait_near_navigation','staking_return_observation','public_words_position','account_overview_headers','account_overview_visible','address_phrase_bounds')
        functions=[node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name in names]
        self.clock=SimpleNamespace(now=0)
        self.clock.monotonic=lambda:self.clock.now
        self.clock.sleep=lambda seconds:setattr(self.clock,'now',self.clock.now+seconds)
        self.desktop=SimpleNamespace(secret_window=mock.Mock(return_value=False),
                                     wait=mock.Mock(return_value=(1,'CryptoWallet')),
                                     geometry=mock.Mock(return_value=(80,100,1440,900)),
                                     focus=mock.Mock(),click=mock.Mock(),
                                     park_pointer=mock.Mock())
        self.rows=mock.Mock()
        self.click=self.desktop.click
        self.report={}
        self.scope={'time':self.clock,'re':re,'desktop':self.desktop,'app':None,
                    'public_rows':self.rows,'click':self.click,'report':self.report,
                    'verify_near_public_contract':mock.Mock(return_value=True),'stage':mock.Mock(),
                    'save':mock.Mock(),'PrivateWindowVisible':type('PrivateWindowVisible',(RuntimeError,),{})}
        exec(compile(ast.Module(body=functions,type_ignores=[]),'near-public-navigation-helper','exec'),self.scope)

    def row(self,words,y,line):
        return [['5','1',str(line),'1','1',str(i),str(120+40*i),str(y),'35','20','99',word]
                for i,word in enumerate(words.split())]

    def overview(self):
        return self.row('Network Native balance In USD Receive address',590,3)+self.row('NEAR',650,2)

    def wallet(self,network='NEAR'):
        return (self.row(network+' mainnet · '+network,280,1)+self.row('Receive address',400,2)
                +(self.row('Wallet Staking',550,3) if network=='NEAR' else []))

    def staking(self):
        return self.wallet()+self.row('AstroStakers',650,4)+self.row('astro-stakers.poolv1.near',690,5)

    def test_same_line_exact_heading_accepts_ocr_separator_without_weakening_words(self):
        for separator in ('·','-','•','.'):
            rows=self.row('NEAR mainnet '+separator+' NEAR',280,1)+self.row('Receive address',400,2)+self.row('Wallet Staking',550,3)
            with self.subTest(separator=separator):
                self.assertTrue(self.scope['near_navigation_state'](rows)['wallet'])
        for heading in ('NEAR testnet · NEAR','Ethereum mainnet · NEAR','NEAR mainnet · ETH'):
            rows=self.row(heading,280,1)+self.row('Receive address',400,2)+self.row('Wallet Staking',550,3)
            with self.subTest(heading=heading):
                self.assertFalse(self.scope['near_navigation_state'](rows)['wallet'])

    def test_near_heading_words_cannot_be_combined_across_ocr_lines(self):
        rows=self.row('NEAR mainnet',280,1)+self.row('NEAR',330,2)+self.row('Receive address',400,3)+self.row('Wallet Staking',550,4)
        self.assertFalse(self.scope['near_navigation_state'](rows)['wallet'])

    def test_overview_receive_column_is_not_a_wallet_copy_marker_or_navigation_block(self):
        state=self.scope['near_navigation_state'](self.overview())
        self.assertTrue(state['mainAccount'])
        self.assertFalse(state['copyAddress'])
        self.assertFalse(state['wallet'])

    def test_management_hide_wallet_does_not_replace_complete_near_section_navigation(self):
        rows=self.wallet()+self.row('Hide wallet',450,20)
        state=self.scope['near_navigation_state'](rows)
        self.assertTrue(state['nearSections']);self.assertTrue(state['wallet'])
        targets=self.scope['near_section_targets'](rows)
        self.assertEqual(targets['Wallet'],(137,560))
        self.assertEqual(targets['Staking'],(177,560))
        for extra in (self.row('Wallet Staking',650,21),self.row('Wallet',550,22)):
            with self.subTest(extra=extra):self.assertIsNone(self.scope['near_section_targets'](rows+extra))
        missing=[row for row in rows if not (row[11]=='Wallet' and int(row[7])==550)]
        self.assertIsNone(self.scope['near_section_targets'](missing))
    def test_complete_near_wallet_staking_heading_never_becomes_a_second_navigation_row(self):
        for separator in ('·','-','•','.'):
            heading=self.row('NEAR Wallet '+separator+' Staking',650,20)
            with self.subTest(separator=separator):
                targets=self.scope['near_section_targets'](self.wallet()+heading)
                self.assertEqual(targets['Wallet'],(137,560))
                self.assertIsNone(self.scope['near_section_targets'](heading))
        # Ignore only the exact known title: an unidentified or second real
        # navigation row cannot be silently hidden as if it were that title.
        for extra in (self.row('Wallet Staking',650,21),self.row('Other Wallet Staking',650,22)):
            with self.subTest(extra=extra):
                self.assertIsNone(self.scope['near_section_targets'](self.wallet()+extra))
    def test_split_ocr_heading_blocks_never_become_inner_wallet_navigation(self):
        for reordered in (False,True):
            heading=self.row('NEAR Wallet · Staking',300,20)
            for index,row in enumerate(heading):row[1:5]=['7',str(40+index),str(50+index),str(60+index)]
            if reordered:heading.reverse()
            with self.subTest(reordered=reordered):
                self.assertIsNone(self.scope['near_section_targets'](heading))
                self.assertEqual(self.scope['near_section_targets'](heading+self.wallet()),{'Wallet':(137,560),'Staking':(177,560)})
    def test_unrelated_near_words_do_not_retire_real_tabs_or_hide_unknown_heading_ambiguity(self):
        distant=self.row('NEAR',550,30);distant[0][6]='0'
        other_baseline=self.row('NEAR',530,31);other_baseline[0][6]='80'
        for extra in (distant,other_baseline):
            with self.subTest(extra=extra):self.assertEqual(self.scope['near_section_targets'](self.wallet()+extra),{'Wallet':(137,560),'Staking':(177,560)})
        unknown_heading=self.row('NEAR Other Wallet Staking',300,40)
        for index,row in enumerate(unknown_heading):row[2]=str(70+index)
        self.assertIsNone(self.scope['near_section_targets'](self.wallet()+unknown_heading))
    def test_dropped_first_wallet_selection_is_reobserved_and_retried_without_other_actions(self):
        self.rows.side_effect=[self.overview()]*9+[self.wallet()]
        self.scope['wait_near_navigation']('wallet',seconds=2)
        self.assertEqual(self.click.call_args_list,[mock.call(137,660)]*2)
        self.assertEqual(self.report['nearNavigation']['wallet']['attempts'],2)
        self.assertTrue(self.report['nearNavigation']['wallet']['observed']['wallet'])
        self.assertEqual(self.desktop.park_pointer.call_count,2)

    def test_staking_waits_for_exact_near_wallet_then_complete_validator_and_contract(self):
        partial=self.wallet()+self.row('AstroStakers',650,4)
        self.rows.side_effect=[self.wallet()]*9+[partial,self.staking()]
        self.scope['wait_near_navigation']('staking',seconds=2)
        self.assertEqual(self.click.call_args_list,[mock.call(177,560)]*2)
        self.assertEqual(self.report['nearNavigation']['staking']['attempts'],2)
        self.assertTrue(self.report['nearNavigation']['staking']['observed']['contract'])

    def test_another_wallet_or_near_word_in_top_tabs_is_never_accepted_as_near(self):
        for rows in (self.wallet('ETH')+self.row('NEAR',205,10),
                     self.wallet('ETH')+self.row('AstroStakers astro-stakers.poolv1.near',650,11),
                     self.row('NEAR mainnet · NEAR Receive address',280,1)+self.row('Wallet',500,2)+self.row('Staking',550,3)):
            with self.subTest(rows=rows):
                self.clock.now=0;self.rows.return_value=rows
                with self.assertRaisesRegex(RuntimeError,'bounded deadline'):
                    self.scope['wait_near_navigation']('staking',seconds=.3)
                self.assertFalse(self.report['nearNavigation']['staking']['observed']['wallet'])
        self.click.assert_not_called()

    def test_unexpected_private_window_aborts_before_pixels_or_another_click(self):
        self.rows.return_value=self.overview()
        self.desktop.secret_window.side_effect=[False,False,True]
        with self.assertRaises(self.scope['PrivateWindowVisible']):
            self.scope['wait_near_navigation']('wallet',seconds=2)
        self.rows.assert_called_once_with()
        self.click.assert_called_once_with(137,660)

    def test_missing_contract_cannot_pass_or_retry_an_operation(self):
        self.rows.return_value=self.wallet()+self.row('AstroStakers astro-stakers.poolv1.near.evil',650,4)
        self.scope['verify_near_public_contract'].return_value=False
        # The complete address is a separate exact OCR token, not a prefix.
        with self.assertRaisesRegex(RuntimeError,'could not be verified exactly'):
            self.scope['wait_near_navigation']('staking',seconds=.3)
        self.assertLess(self.clock.now,.5)
        self.assertFalse(self.report['nearNavigation']['staking']['observed']['contract'])
        self.click.assert_not_called()

    def test_unknown_public_page_cannot_select_a_near_label(self):
        for rows in (self.row('Settings NEAR',280,1),self.wallet('ETH')):
            with self.subTest(rows=rows):
                self.clock.now=0;self.rows.return_value=rows
                with self.assertRaisesRegex(RuntimeError,'bounded deadline'):
                    self.scope['wait_near_navigation']('wallet',seconds=.3)
        self.click.assert_not_called()

    def test_private_window_after_observation_blocks_pointer_input(self):
        self.rows.return_value=self.overview()
        self.desktop.secret_window.side_effect=[False,True]
        with self.assertRaises(self.scope['PrivateWindowVisible']):
            self.scope['wait_near_navigation']('wallet',seconds=2)
        self.rows.assert_called_once_with()
        self.click.assert_not_called()

    def test_unknown_target_is_rejected_before_any_capture_or_action(self):
        for target in ('Stake','Withdraw all','Send','Refresh staking state','NEAR'):
            with self.subTest(target=target),self.assertRaisesRegex(RuntimeError,'Unexpected'):
                self.scope['wait_near_navigation'](target)
        self.rows.assert_not_called();self.click.assert_not_called()

    def test_exit_does_not_become_a_retry_or_success(self):
        self.scope['app']=SimpleNamespace(poll=lambda:23)
        with self.assertRaisesRegex(RuntimeError,'exited'):
            self.scope['wait_near_navigation']('wallet')
        self.rows.assert_not_called();self.click.assert_not_called()

    def test_return_observations_preserve_short_circuit_and_record_only_public_booleans(self):
        self.rows.return_value=self.wallet()+self.row('PRIVATE_OCR_CANARY',750,10)
        primary=mock.Mock(return_value=False);secondary=mock.Mock(return_value='Send')
        self.scope['wallet_page_visible']=primary;self.scope['text']=secondary
        self.assertFalse(self.scope['staking_return_observation']('wallet'))
        self.rows.assert_called_once_with();primary.assert_called_once_with(self.rows.return_value);secondary.assert_not_called()
        primary.return_value=True
        self.assertTrue(self.scope['staking_return_observation']('wallet'))
        self.assertEqual(self.rows.call_count,2);secondary.assert_called_once_with()
        self.assertEqual(self.report['stakingReturn']['walletSamples'][0]['send'],False)
        self.assertEqual(self.report['stakingReturn']['walletSamples'][1]['send'],True)
        self.assertNotIn('PRIVATE_OCR_CANARY',json.dumps(self.report));self.click.assert_not_called()

    def test_overview_return_remains_false_until_both_original_markers_are_observed(self):
        self.rows.return_value=self.overview()
        self.scope['text']=mock.Mock(return_value='Another wallet')
        self.assertFalse(self.scope['staking_return_observation']('overview'))
        self.scope['text'].return_value='Ethereum'
        self.assertTrue(self.scope['staking_return_observation']('overview'))
        self.assertEqual(self.rows.call_count,2);self.assertEqual(self.scope['text'].call_count,2)
        self.assertEqual([sample['ethereum'] for sample in self.report['stakingReturn']['overviewSamples']],[False,True])
        self.click.assert_not_called()
        with self.assertRaisesRegex(RuntimeError,'Unexpected'):
            self.scope['staking_return_observation']('Withdraw all')
        self.assertEqual(self.rows.call_count,2)


class WailsPublicContractOCR(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('near_contract_crop','decode_near_contract','verify_near_public_contract')
        functions=[node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name in names]
        self.folder=tempfile.TemporaryDirectory(prefix='wallet-public-contract-')
        self.addCleanup(self.folder.cleanup)
        self.desktop=SimpleNamespace(wait=mock.Mock(return_value=(1,'CryptoWallet')),
                                     geometry=mock.Mock(return_value=(80,100,1440,900)))
        self.report={}
        self.rows=mock.Mock()
        self.scroll=mock.Mock()
        self.scope={'Image':Image,'ImageOps':ImageOps,'io':io,'hashlib':hashlib,
                    'time':time,'subprocess':subprocess,'desktop':self.desktop,
                    'appearance':{'theme':'light'},'report':self.report,
                    'public_rows':self.rows,'scroll_public':self.scroll,
                    'REPORTS':pathlib.Path(self.folder.name),
                    'args':SimpleNamespace(report_name='owned-contract')}
        exec(compile(ast.Module(body=functions,type_ignores=[]),'wails-public-contract-helper','exec'),self.scope)
        self.fixture=ROOT/'tests/e2e/fixtures/near-public-contract.png'

    def label(self,y=700):
        return [['5','1','1','1','1',str(i),str(160+i*55),str(y),'50','18','99',word]
                for i,word in enumerate(('Exact','contract'))]

    def test_actual_guarded_public_fixture_has_exact_identity_without_decoder_hints(self):
        metadata=json.loads(self.fixture.with_suffix('.json').read_text())
        self.assertEqual(hashlib.sha256(self.fixture.read_bytes()).hexdigest(),metadata['fixtureSHA256'])
        with Image.open(self.fixture) as picture:
            self.assertTrue(self.scope['decode_near_contract'](picture,time.monotonic()+10))
        self.assertEqual(list(pathlib.Path(self.folder.name).iterdir()),[])

    def test_actual_decoder_rejects_visually_confusable_wrong_public_contracts(self):
        metadata=json.loads(self.fixture.with_suffix('.json').read_text())
        for name,negative in metadata['negativeFixtures'].items():
            path=self.fixture.parent/name
            with self.subTest(fixture=name):
                self.assertEqual(hashlib.sha256(path.read_bytes()).hexdigest(),negative['fixtureSHA256'])
                with Image.open(path) as picture:
                    self.assertFalse(self.scope['decode_near_contract'](picture,time.monotonic()+10))

    def test_only_whitespace_can_change_in_exact_contract_decoder(self):
        for value,expected in ((b'astro-stakers.poolv1.near\n',True),
                               (b'astro-stakers. poolv1.near\n',True),
                               (b'astro-stakers.poolvl.near\n',False),
                               (b'astro-stakers.poolvI.near\n',False),
                               (b'astro-stakers.poolv7.near\n',False),
                               (b'astro-stakers.poolv1.near.evil\n',False),
                               (b'astro-stakers.poolv1.near other\n',False),
                               (b'astro.stakers.poolv1.near\n',False)):
            with self.subTest(value=value),mock.patch.object(subprocess,'check_output',return_value=value) as decoder:
                self.assertEqual(self.scope['decode_near_contract'](Image.new('RGB',(523,52),'white'),time.monotonic()+10),expected)
                for call in decoder.call_args_list:
                    self.assertEqual(call.args[0],['tesseract','stdin','stdout','--psm','7'])
                    self.assertLessEqual(call.kwargs['timeout'],10)
        self.assertTrue(all(set(row)=={'scale','psm','matched','recognizedBytes','recognizedSHA256'} for row in self.report['nearContractOCR']))

    def test_decoder_timeout_or_expired_budget_cannot_become_a_match(self):
        with mock.patch.object(subprocess,'check_output') as decoder:
            self.assertFalse(self.scope['decode_near_contract'](Image.new('RGB',(523,52)),time.monotonic()-1))
            decoder.assert_not_called()
        for error in (subprocess.TimeoutExpired('tesseract',1),subprocess.CalledProcessError(1,'tesseract')):
            with mock.patch.object(subprocess,'check_output',side_effect=error),self.assertRaises(type(error)):
                self.scope['decode_near_contract'](Image.new('RGB',(523,52)),time.monotonic()+1)
        self.assertNotIn('nearContractOCR',self.report)

    def test_crop_requires_unique_readonly_label_and_complete_public_viewport(self):
        picture=Image.new('RGB',(1600,1100),'white')
        crop,bounds=self.scope['near_contract_crop'](self.label(),picture)
        self.assertEqual(bounds,(157,720,680,772))
        self.assertEqual(crop.size,(523,52))
        self.assertIsNone(self.scope['near_contract_crop']([],picture))
        self.assertIsNone(self.scope['near_contract_crop'](self.label(930),picture))
        self.assertIsNone(self.scope['near_contract_crop'](self.label(),Image.new('RGB',(500,700))))
        with self.assertRaisesRegex(RuntimeError,'ambiguous'):
            self.scope['near_contract_crop'](self.label()+self.label(800),picture)
        self.desktop.geometry.return_value=(500,100,1000,900)
        self.assertIsNone(self.scope['near_contract_crop'](self.label(),picture))

    def test_failed_decoder_saves_only_immutable_anchored_public_region_and_hash(self):
        picture=Image.new('RGB',(1600,1100),'white')
        self.rows.return_value=(self.label(),picture)
        self.scope['decode_near_contract']=mock.Mock(return_value=False)
        self.assertFalse(self.scope['verify_near_public_contract'](time.monotonic()+10))
        self.rows.assert_called_once_with(with_picture=True)
        self.scroll.assert_not_called()
        files=list(pathlib.Path(self.folder.name).iterdir())
        self.assertEqual([path.name for path in files],['owned-contract-near-public-contract.png'])
        with Image.open(files[0]) as saved:self.assertEqual(saved.size,(523,52))
        self.assertEqual(self.report['nearContractPublicRegion']['failureArtifactSHA256'],hashlib.sha256(files[0].read_bytes()).hexdigest())

    def test_clipped_readonly_line_scrolls_without_navigation_or_transaction_actions(self):
        picture=Image.new('RGB',(1600,1100),'white')
        self.rows.side_effect=[(self.label(930),picture),(self.label(),picture)]
        self.scope['decode_near_contract']=mock.Mock(return_value=True)
        self.assertTrue(self.scope['verify_near_public_contract'](time.monotonic()+10))
        self.scroll.assert_called_once_with(5,2)
        self.assertEqual(list(pathlib.Path(self.folder.name).iterdir()),[])

    def test_private_guard_failure_cannot_create_a_public_failure_artifact(self):
        private=type('PrivateWindowVisible',(RuntimeError,),{})
        self.rows.side_effect=private('private pixels refused')
        self.scope['decode_near_contract']=mock.Mock()
        with self.assertRaises(private):self.scope['verify_near_public_contract'](time.monotonic()+10)
        self.scope['decode_near_contract'].assert_not_called()
        self.scroll.assert_not_called()
        self.assertEqual(list(pathlib.Path(self.folder.name).iterdir()),[])


class WailsAppearanceCapture(unittest.TestCase):
    def setUp(self):
        tree = ast.parse((ROOT / 'scripts/wails-wallet-test.py').read_text())
        functions = [node for node in tree.body if isinstance(node, ast.FunctionDef)
                     and node.name in ('palette', 'masked_field_rectangles', 'public_picture')]
        self.x = SimpleNamespace(**{name: mock.Mock() for name in
                                 ('XGrabServer', 'XSync', 'XUngrabServer', 'XFlush')})
        self.desktop = SimpleNamespace(d=object(), secret_window=mock.Mock(return_value=False),
                                       image=mock.Mock())
        self.scope = {'appearance': {'theme': 'light', 'fontSize': 18},
                      'mod': SimpleNamespace(X=self.x), 'desktop': self.desktop,
                      'PrivateWindowVisible': type('PrivateWindowVisible', (RuntimeError,), {})}
        self.desktop.grab_server = lambda: self.x.XGrabServer(self.desktop.d)
        self.desktop.ungrab_server = lambda: (self.x.XUngrabServer(self.desktop.d), self.x.XFlush(self.desktop.d))
        exec(compile(ast.Module(body=functions, type_ignores=[]), 'wails-appearance-test-helper', 'exec'), self.scope)

    def test_both_themes_locate_two_whole_masked_fields_and_exclude_footer(self):
        for theme in ('light', 'dark'):
            with self.subTest(theme=theme):
                self.scope['appearance']['theme'] = theme
                colors = self.scope['palette']()
                picture = Image.new('RGB', (800, 700), colors['page'])
                bounds = (50, 30, 680, 528)
                for top in (250, 360):
                    ImageDraw.Draw(picture).rounded_rectangle((76,top,703,top+53),radius=6,fill=colors['input'],outline=colors['border'])
                # A footer with the same surface color must not be mistaken
                # for a third password field, even in the light theme.
                picture.paste(colors['input'], (50, 484, 730, 558))
                self.assertEqual(self.scope['masked_field_rectangles'](picture, bounds, colors['input']),
                                 [(250, 303), (360, 413)])
                picture.paste(colors['page'], (76, 360, 704, 414))
                self.assertEqual(self.scope['masked_field_rectangles'](picture, bounds, colors['input']),
                                 [(250, 303)], 'a missing or clipped secret field cannot be invented')

    def test_private_dialog_blocks_new_appearance_capture_before_any_pixels(self):
        self.desktop.secret_window.return_value = True
        with self.assertRaises(self.scope['PrivateWindowVisible']):
            self.scope['public_picture']()
        self.desktop.image.assert_not_called()
        self.x.XGrabServer.assert_called_once_with(self.desktop.d)
        self.x.XUngrabServer.assert_called_once_with(self.desktop.d)

    def test_focused_empty_input_caret_cannot_split_a_real_entry_into_missing_fields(self):
        for theme in ('light','dark'):
            with self.subTest(theme=theme):
                self.scope['appearance']['theme']=theme
                colors=self.scope['palette']()
                picture=Image.new('RGB',(800,700),colors['surface'])
                for top in (250,360):
                    ImageDraw.Draw(picture).rounded_rectangle((76,top,703,top+53),radius=6,fill=colors['input'],outline=colors['border'])
                # The old x+40 probe falls exactly on the ordinary empty
                # input caret (26px body inset + border +12px text padding).
                ImageDraw.Draw(picture).line((90,265,90,289),fill='white' if theme=='dark' else 'black')
                self.assertEqual(self.scope['masked_field_rectangles'](picture,(50,30,680,528),colors['input']),
                                 [(250,303),(360,413)])

    def test_capture_and_conversion_exception_always_release_owned_server(self):
        self.desktop.image.side_effect = RuntimeError('synthetic capture failure')
        with self.assertRaisesRegex(RuntimeError, 'synthetic capture failure'):
            self.scope['public_picture']()
        self.x.XUngrabServer.assert_called_once_with(self.desktop.d)
        self.x.XFlush.assert_called_once_with(self.desktop.d)


class WailsOwnedServerGuard(unittest.TestCase):
    def setUp(self):
        tree = ast.parse((ROOT / 'scripts/wails-wallet-test.py').read_text())
        desktop = next(node for node in tree.body if isinstance(node, ast.ClassDef) and node.name == 'Desktop')
        methods = [node for node in desktop.body if isinstance(node, ast.FunctionDef)
                   and node.name in ('grab_server', 'ungrab_server', 'windows')]
        copied = ast.ClassDef(name='Desktop', bases=[ast.Name(id='Base', ctx=ast.Load())],
                              keywords=[], body=methods, decorator_list=[])
        public = next(node for node in tree.body if isinstance(node, ast.FunctionDef) and node.name == 'public_rows')
        self.events = []
        self.fail_enumeration = False
        owner = self

        class Base:
            def windows(self):
                owner.assertGreater(self._server_grab_depth, 0)
                owner.events.append('enumerate')
                if owner.fail_enumeration:
                    raise RuntimeError('synthetic retiring-window failure')
                return [(1, 'CryptoWallet')]

        self.x = SimpleNamespace(XGrabServer=mock.Mock(side_effect=lambda _: self.events.append('grab')),
                                 XUngrabServer=mock.Mock(side_effect=lambda _: self.events.append('ungrab')),
                                 XFlush=mock.Mock(), XSync=mock.Mock())
        self.scope = {'Base': Base, 'mod': SimpleNamespace(X=self.x), 'Image': Image,
                      'ImageOps': ImageOps, 'appearance': {'theme': 'light', 'fontSize': 18},
                      'io': io, 'subprocess': SimpleNamespace(check_output=mock.Mock(return_value=b'header\n'), DEVNULL=subprocess.DEVNULL),
                      'PrivateWindowVisible': type('PrivateWindowVisible', (RuntimeError,), {})}
        module = ast.fix_missing_locations(ast.Module(body=[copied, public], type_ignores=[]))
        exec(compile(module, 'wails-owned-server-test-helper', 'exec'), self.scope)
        self.desktop = self.scope['Desktop']()
        self.desktop.d = object()
        self.scope['desktop'] = self.desktop

        def private():
            self.desktop.windows()
            return False

        def pixels():
            self.assertEqual(self.desktop._server_grab_depth, 1)
            self.assertNotIn('ungrab', self.events)
            self.events.append('pixels')
            return Image.new('RGB', (4, 4), 'white')

        self.desktop.secret_window = private
        self.desktop.image = mock.Mock(side_effect=pixels)

    def test_nested_enumeration_keeps_public_guard_held_until_pixel_capture(self):
        self.assertEqual(self.scope['public_rows'](), [])
        self.assertEqual(self.events, ['grab', 'enumerate', 'pixels', 'ungrab'])
        self.assertEqual(self.desktop._server_grab_depth, 0)
        self.x.XGrabServer.assert_called_once_with(self.desktop.d)
        self.x.XUngrabServer.assert_called_once_with(self.desktop.d)

    def test_one_to_one_public_ocr_preserves_exact_word_coordinates_and_guard(self):
        decoder=self.scope['subprocess'].check_output
        decoder.return_value=b'header\n5\t1\t1\t1\t1\t1\t1\t2\t3\t4\t99\tUse\n'
        rows=self.scope['public_rows'](ocr_scale=1)
        self.assertEqual(rows[0][6:10],['1','2','3','4'])
        self.assertEqual(self.events,['grab','enumerate','pixels','ungrab'])
        self.assertEqual(decoder.call_args.args[0],['tesseract','stdin','stdout','--psm','11','tsv'])
        with Image.open(io.BytesIO(decoder.call_args.kwargs['input'])) as capture:self.assertEqual(capture.size,(4,4))

    def test_unexpected_public_ocr_scale_is_rejected_before_any_pixels(self):
        for scale in (0,3,-1):
            with self.subTest(scale=scale),self.assertRaisesRegex(RuntimeError,'OCR scale'):
                self.scope['public_rows'](ocr_scale=scale)
        self.desktop.image.assert_not_called()
        self.scope['subprocess'].check_output.assert_not_called()
        self.assertEqual(self.events,[])

    def test_geometry_and_original_public_pixels_are_captured_under_the_same_guard(self):
        def geometry(window):
            self.assertEqual(window,1)
            self.assertEqual(self.desktop._server_grab_depth,1)
            self.assertNotIn('ungrab',self.events)
            self.events.append('geometry')
            return (0,0,4,4)
        self.desktop.geometry=mock.Mock(side_effect=geometry)
        rows,picture,geometry=self.scope['public_rows'](contrast=True,with_picture=True,with_geometry=True)
        self.assertEqual(rows,[])
        self.assertEqual(geometry,(0,0,4,4))
        self.assertEqual(picture.mode,'RGB','the returned immutable picture must precede any contrast transform')
        self.assertEqual(self.events,['grab','enumerate','enumerate','geometry','pixels','ungrab'])
        self.assertEqual(self.desktop._server_grab_depth,0)

    def test_geometry_capture_never_reads_private_pixels_or_window_geometry(self):
        self.desktop.secret_window=mock.Mock(return_value=True)
        self.desktop.geometry=mock.Mock()
        with self.assertRaises(self.scope['PrivateWindowVisible']):
            self.scope['public_rows'](with_picture=True,with_geometry=True)
        self.desktop.geometry.assert_not_called()
        self.desktop.image.assert_not_called()
        self.scope['subprocess'].check_output.assert_not_called()
        self.assertEqual(self.events,['grab','ungrab'])
        self.assertEqual(self.desktop._server_grab_depth,0)

    def test_geometry_capture_rejects_ambiguous_public_windows_before_pixels(self):
        self.desktop.windows=mock.Mock(return_value=[(1,'CryptoWallet'),(2,'CryptoWallet · another')])
        self.desktop.geometry=mock.Mock()
        with self.assertRaisesRegex(RuntimeError,'not unique'):
            self.scope['public_rows'](with_picture=True,with_geometry=True)
        self.desktop.geometry.assert_not_called()
        self.desktop.image.assert_not_called()
        self.assertEqual(self.events,['grab','ungrab'])
        self.assertEqual(self.desktop._server_grab_depth,0)

    def test_enumeration_failure_releases_only_its_depth_and_outer_finally_releases_once(self):
        self.fail_enumeration = True
        self.desktop.grab_server()
        with self.assertRaisesRegex(RuntimeError, 'retiring-window'):
            self.desktop.windows()
        self.assertEqual(self.desktop._server_grab_depth, 1)
        self.x.XUngrabServer.assert_not_called()
        self.desktop.ungrab_server()
        self.assertEqual(self.desktop._server_grab_depth, 0)
        self.x.XUngrabServer.assert_called_once_with(self.desktop.d)
        self.desktop.image.assert_not_called()

    def test_sync_failure_restores_standalone_guard_and_unbalanced_release_is_rejected(self):
        self.x.XSync.side_effect = RuntimeError('synthetic sync failure')
        with self.assertRaisesRegex(RuntimeError, 'sync failure'):
            self.desktop.windows()
        self.assertEqual(self.desktop._server_grab_depth, 0)
        self.x.XUngrabServer.assert_called_once_with(self.desktop.d)
        with self.assertRaisesRegex(RuntimeError, 'not held'):
            self.desktop.ungrab_server()
        self.x.XUngrabServer.assert_called_once_with(self.desktop.d)


class WailsPrivateCopyNavigation(unittest.TestCase):
    def setUp(self):
        tree = ast.parse((ROOT / 'scripts/wails-wallet-test.py').read_text())
        function = next(node for node in tree.body if isinstance(node, ast.FunctionDef) and node.name == 'private_click')
        self.desktop = SimpleNamespace(d=object(), wait=mock.Mock(return_value=(7, 'Back up recovery phrase')),
                                       prompt_geometry=mock.Mock(return_value=(460, 220, 680, 660)), click=mock.Mock())
        self.rows = mock.Mock()
        self.motion, self.button, self.flush = mock.Mock(), mock.Mock(), mock.Mock()
        self.scope = {'desktop': self.desktop, 'private_rows': self.rows,
                      'mod': SimpleNamespace(T=SimpleNamespace(XTestFakeMotionEvent=self.motion, XTestFakeButtonEvent=self.button),
                                             X=SimpleNamespace(XFlush=self.flush)),
                      'time': SimpleNamespace(sleep=mock.Mock())}
        exec(compile(ast.Module(body=[function], type_ignores=[]), 'wails-private-copy-test-helper', 'exec'), self.scope)

    def test_recovery_copy_scrolls_and_clicks_its_actual_label_in_the_main_window(self):
        copy = ['5', '1', '1', '1', '1', '1', '100', '200', '40', '20', '99', 'Copy']
        phrase = copy[:]
        phrase[11] = 'phrase'
        self.rows.side_effect = [[], [copy, phrase]]
        self.scope['private_click']('Back up recovery phrase', 'Copy phrase')
        self.rows.assert_has_calls([mock.call('Back up recovery phrase')] * 2)
        self.motion.assert_called_once_with(self.desktop.d, -1, 1122, 550, 0)
        self.assertEqual(self.button.call_count, 6)
        self.desktop.click.assert_called_once_with(580, 430)

    def test_unknown_private_prompt_or_action_is_rejected_before_pixels_or_input(self):
        for prefix, words in (('Verify receive address', 'Copy phrase'),
                              ('Back up recovery phrase', 'Done'),
                              ('Unlock local wallet', 'Continue')):
            with self.subTest(prefix=prefix, words=words):
                with self.assertRaisesRegex(RuntimeError, 'Unexpected private control'):
                    self.scope['private_click'](prefix, words)
        self.rows.assert_not_called()
        self.desktop.wait.assert_not_called()
        self.desktop.click.assert_not_called()
        self.motion.assert_not_called()

    def test_initial_setup_copy_is_an_ordinary_explicit_dialog_action_too(self):
        copy=['5','1','1','1','1','1','100','200','40','20','99','Copy']
        phrase=copy[:];phrase[11]='phrase'
        self.rows.return_value=[copy,phrase]
        self.scope['private_click']('Record recovery phrase','Copy phrase')
        self.rows.assert_called_once_with('Record recovery phrase')
        self.desktop.click.assert_called_once_with(580,430)
        self.motion.assert_not_called()

    def test_missing_control_has_a_finite_body_scroll_bound_and_never_clicks(self):
        self.rows.return_value = []
        with self.assertRaisesRegex(RuntimeError, 'no private OCR diagnostic retained'):
            self.scope['private_click']('Back up recovery phrase', 'Copy phrase')
        self.assertEqual(self.rows.call_count, 8)
        self.assertEqual(self.motion.call_count, 8)
        self.desktop.click.assert_not_called()


class PublicStatusTiming(unittest.TestCase):
    def setUp(self):
        tree = ast.parse((ROOT / 'scripts/unlock-layout.py').read_text())
        functions = [node for node in tree.body if isinstance(node, ast.FunctionDef)
                     and node.name in ('capture_public_status', 'status_text', 'observe_status_expiry')]
        self.clock = SimpleNamespace(now=100.0)
        self.clock.monotonic = lambda: self.clock.now
        self.clock.sleep = lambda seconds: setattr(self.clock, 'now', self.clock.now + seconds)
        self.bounds = (20, 30, 800, 600)
        self.locked = False
        self.capture_times = []
        self.expires_at = 107.0

        def grab(display):
            self.assertFalse(self.locked)
            self.locked = True

        def release(display):
            self.assertTrue(self.locked)
            self.locked = False

        def image():
            self.assertTrue(self.locked)
            self.capture_times.append(self.clock.now)
            picture = Image.new('RGB', (1000, 800), 'red')
            x, y, width, height = self.bounds
            # The public producer follows its own clock. Red pixels above
            # the status bar must never reach the status decoder.
            color = 'white' if self.clock.now < self.expires_at else 'black'
            picture.paste(color, (x, y + height - 52, x + width, y + height))
            return picture

        self.x = SimpleNamespace(XGrabServer=mock.Mock(side_effect=grab), XSync=mock.Mock(),
                                 XUngrabServer=mock.Mock(side_effect=release), XFlush=mock.Mock())
        self.desktop = SimpleNamespace(d=object(), secret_window=mock.Mock(return_value=False),
                                       windows=mock.Mock(return_value=[(17, 'CryptoWallet')]),
                                       geometry=mock.Mock(return_value=self.bounds), image=mock.Mock(side_effect=image))
        self.scope = {'mod': SimpleNamespace(X=self.x), 'desktop': self.desktop, 'time': self.clock,
                      'Image': Image, 'ImageOps': ImageOps, 'io': io, 'subprocess': subprocess}
        exec(compile(ast.Module(body=functions, type_ignores=[]), 'unlock-status-test-helper', 'exec'), self.scope)
        self.decode_starts = []

        def decode(picture):
            self.assertFalse(self.locked)
            self.assertEqual(picture.size, (800, 52))
            self.assertEqual(len(self.capture_times), 2, 'both public captures must precede OCR')
            self.decode_starts.append(self.clock.now)
            visible = picture.getpixel((0, 0)) == (255, 255, 255)
            self.clock.now += 3.4
            return 'status request cancelled.' if visible else 'status'

        self.decoder = mock.Mock(side_effect=decode)
        self.scope['status_text'] = self.decoder

    def observe(self):
        return self.scope['observe_status_expiry'](100.0, self.bounds)

    def test_slow_ocr_cannot_change_fixed_public_observation_times(self):
        result = self.observe()
        self.assertTrue(result['visibleBeforeExpiry'])
        self.assertTrue(result['absentAfterExpiry'])
        self.assertAlmostEqual(result['preExpiryCaptureSecondsAfterCancel'], 6.8)
        self.assertAlmostEqual(result['postExpiryCaptureSecondsAfterCancel'], 8.0)
        self.assertEqual(result['captureIntervalsSecondsAfterCancel'], [[6.8, 6.8], [8.0, 8.0]])
        self.assertEqual(result['maximumAbsenceCaptureSeconds'], 8.5)
        self.assertEqual(result['ocrCompletedSecondsAfterCancel'], 14.8)
        self.assertEqual(result['ocrSeconds'], 6.8)
        self.assertEqual(len(self.capture_times), 2)
        self.assertGreaterEqual(self.decode_starts[0], self.capture_times[1])

    def test_real_early_expiry_and_persistent_messages_remain_failures(self):
        for expires, visible, absent in ((106.5, False, True), (120.0, True, False)):
            with self.subTest(expires=expires):
                self.clock.now = 100.0
                self.capture_times.clear()
                self.expires_at = expires
                result = self.observe()
                self.assertEqual(result['visibleBeforeExpiry'], visible)
                self.assertEqual(result['absentAfterExpiry'], absent)
                self.assertFalse(result['visibleBeforeExpiry'] and result['absentAfterExpiry'])

    def test_ambiguous_or_unreadable_postexpiry_text_cannot_prove_expiry(self):
        for value in ('', 'unrelated error', 'status request cancellect.'):
            with self.subTest(text=value):
                self.clock.now = 100.0
                self.capture_times.clear()
                self.decoder.side_effect = ['status request cancelled.', value]
                result = self.observe()
                self.assertTrue(result['visibleBeforeExpiry'])
                self.assertFalse(result['absentAfterExpiry'])

    def test_slow_capture_cannot_be_reported_as_on_time(self):
        original = self.desktop.image.side_effect
        def slow_image():
            picture = original()
            self.clock.now += .25
            return picture
        self.desktop.image.side_effect = slow_image
        with self.assertRaisesRegex(RuntimeError, 'bounded observation time'):
            self.observe()
        self.decoder.assert_not_called()
        self.assertEqual(len(self.capture_times), 1)
        self.assertFalse(self.locked)

    def test_late_postexpiry_capture_is_rejected_before_any_decoding(self):
        original = self.desktop.image.side_effect
        def delayed_second_image():
            picture = original()
            if len(self.capture_times) == 2:
                self.clock.now += .6
            return picture
        self.desktop.image.side_effect = delayed_second_image
        with self.assertRaisesRegex(RuntimeError, 'bounded observation time'):
            self.observe()
        self.decoder.assert_not_called()
        self.assertEqual(len(self.capture_times), 2)
        self.assertFalse(self.locked)

    def test_private_prompt_guard_blocks_all_pixel_capture_and_decoding(self):
        self.desktop.secret_window.return_value = True
        with self.assertRaisesRegex(RuntimeError, 'private prompt'):
            self.observe()
        self.desktop.image.assert_not_called()
        self.decoder.assert_not_called()
        self.assertEqual(self.x.XUngrabServer.call_count, 1)
        self.assertFalse(self.locked)

    def test_private_prompt_between_samples_blocks_the_second_capture_and_all_ocr(self):
        self.desktop.secret_window.side_effect = [False, True]
        with self.assertRaisesRegex(RuntimeError, 'private prompt'):
            self.observe()
        self.assertEqual(self.desktop.image.call_count, 1)
        self.decoder.assert_not_called()
        self.assertEqual(self.x.XUngrabServer.call_count, 2)
        self.assertFalse(self.locked)

    def test_unexpected_or_additional_windows_never_reach_pixel_capture(self):
        for windows in ([], [(18, 'cryptowallet')], [(18, 'CryptoWallet — Unlock local wallet')],
                        [(17, 'CryptoWallet'), (18, 'Record recovery phrase')],
                        [(17, 'CryptoWallet'), (18, 'CryptoWallet')]):
            with self.subTest(windows=windows):
                self.desktop.windows.return_value = windows
                with self.assertRaisesRegex(RuntimeError, 'Unexpected window'):
                    self.scope['capture_public_status'](self.bounds)
                self.assertFalse(self.locked)
        self.desktop.image.assert_not_called()
        self.decoder.assert_not_called()

    def test_window_geometry_drift_fails_before_pixels(self):
        self.desktop.geometry.return_value = (21, 30, 800, 600)
        with self.assertRaisesRegex(RuntimeError, 'geometry changed'):
            self.scope['capture_public_status'](self.bounds)
        self.desktop.image.assert_not_called()
        self.decoder.assert_not_called()
        self.assertFalse(self.locked)

    def test_capture_exception_releases_only_the_owned_server(self):
        self.desktop.image.side_effect = RuntimeError('controlled public capture failure')
        with self.assertRaisesRegex(RuntimeError, 'capture failure'):
            self.observe()
        self.assertEqual(self.x.XUngrabServer.call_count, 1)
        self.assertEqual(self.x.XFlush.call_count, 1)
        self.assertFalse(self.locked)
        self.decoder.assert_not_called()

    def test_sync_exception_releases_the_owned_server_before_any_pixels(self):
        self.x.XSync.side_effect = RuntimeError('controlled owned-server sync failure')
        with self.assertRaisesRegex(RuntimeError, 'sync failure'):
            self.observe()
        self.assertEqual(self.x.XUngrabServer.call_count, 1)
        self.assertEqual(self.x.XFlush.call_count, 1)
        self.assertFalse(self.locked)
        self.desktop.image.assert_not_called()
        self.decoder.assert_not_called()

    def test_bounded_ocr_receives_only_the_immutable_public_crop(self):
        tree = ast.parse((ROOT / 'scripts/unlock-layout.py').read_text())
        function = next(node for node in tree.body if isinstance(node, ast.FunctionDef) and node.name == 'status_text')
        exec(compile(ast.Module(body=[function], type_ignores=[]), 'unlock-status-decoder', 'exec'), self.scope)
        picture = Image.new('RGB', (800, 52), 'black')
        def decode(command, **options):
            self.assertEqual(command, ['tesseract', 'stdin', 'stdout', '--psm', '7'])
            self.assertEqual(options['timeout'], 20)
            with Image.open(io.BytesIO(options['input'])) as image:
                self.assertEqual(image.size, (1600, 104))
            return b'Status\n'
        with mock.patch.object(subprocess, 'check_output', side_effect=decode):
            self.assertEqual(self.scope['status_text'](picture), 'status')
        for error in (subprocess.TimeoutExpired('tesseract', 20), subprocess.CalledProcessError(1, 'tesseract')):
            with mock.patch.object(subprocess, 'check_output', side_effect=error):
                with self.assertRaises(type(error)):
                    self.scope['status_text'](picture)
        self.desktop.image.assert_not_called()


class WailsEVMAssetSelector(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        definition=next(n for n in tree.body if isinstance(n,ast.FunctionDef) and n.name=='evm_asset_button_target')
        self.colors={'button':(233,238,245),'disabled':(245,247,250)}
        scope={'palette':lambda:self.colors}
        exec(compile(ast.Module(body=[definition],type_ignores=[]),'asset-selector-helper','exec'),scope)
        self.target=scope['evm_asset_button_target']
        self.picture=Image.new('RGB',(400,240),'white')
        for yy in range(100,144):
            for xx in range(40,126):self.picture.putpixel((xx,yy),self.colors['button'])
        def word(text,left,width):return ['5','1','1','1','1','1',str(left),'114',str(width),'14','95',text]
        self.rows=[word('USDT',55,45),word('Unknown',145,75),word('USDT',230,45)]
        self.bounds=(20,20,360,200)

    def locate(self,require_enabled=True):
        return self.target('USDT',self.rows,self.picture,self.bounds,80,require_enabled)

    def test_exact_symbol_in_bounded_button_left_of_balance_is_selected(self):
        self.assertEqual(self.locate(),(77,121))

    def test_new_default_usdc_uses_the_same_strict_button_geometry(self):
        for row in self.rows:
            if row[11]=='USDT':row[11]='USDC'
        self.assertEqual(self.target('USDC',self.rows,self.picture,self.bounds,80,True),(77,121))
        self.rows=self.rows[1:]
        self.assertIsNone(self.target('USDC',self.rows,self.picture,self.bounds,80,True))

    def test_unreviewed_selector_target_is_not_admitted(self):
        with self.assertRaises(RuntimeError):
            self.target('ARB',self.rows,self.picture,self.bounds,80,True)

    def test_value_only_balance_cell_does_not_repeat_the_token_symbol(self):
        self.rows=self.rows[:2]
        self.assertEqual(self.locate(),(77,121))

    def test_ocr_box_merged_with_border_is_rejected_without_weakening_clean_glyph_bounds(self):
        clean=list(self.rows[0])
        self.rows[0][7]='99';self.rows[0][9]='44'
        self.assertIsNone(self.locate())
        self.rows[0]=clean
        self.assertEqual(self.locate(),(77,121))

    def test_balance_glyph_cannot_replace_missing_button_text(self):
        self.rows=self.rows[1:]
        self.assertIsNone(self.locate())

    def test_wrong_symbol_is_not_repaired_or_substituted(self):
        self.rows[0][11]='usSDT'
        self.assertIsNone(self.locate())

    def test_candidate_outside_owned_bounds_is_rejected(self):
        self.rows[0][7]='4'
        self.assertIsNone(self.locate())

    def test_disabled_selector_can_be_observed_but_not_clicked(self):
        for yy in range(100,144):
            for xx in range(40,126):self.picture.putpixel((xx,yy),self.colors['disabled'])
        self.assertIsNone(self.locate())
        self.assertEqual(self.locate(False),(77,121))

    def test_unbounded_fill_is_not_a_button(self):
        self.picture=Image.new('RGB',(400,240),self.colors['button'])
        self.assertIsNone(self.locate())


class WailsEVMContractTooltip(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        definition=next(n for n in tree.body if isinstance(n,ast.FunctionDef) and n.name=='exact_evm_contract_text')
        scope={'re':re}
        exec(compile(ast.Module(body=[definition],type_ignores=[]),'exact-contract-helper','exec'),scope)
        self.decode=scope['exact_evm_contract_text']
        self.contract='0xdAC17F958D2ee523a2206206994597C13D831ec7'

    def decimal(self,rows,picture,bounds,row_y,expected):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        definition=next(n for n in tree.body if isinstance(n,ast.FunctionDef) and n.name=='public_decimal_cell')
        scope={'ImageOps':ImageOps,'Image':Image,'io':io,'subprocess':subprocess}
        exec(compile(ast.Module(body=[definition],type_ignores=[]),'decimal-cell-helper','exec'),scope)
        return scope['public_decimal_cell'](rows,picture,bounds,row_y,expected)

    def test_full_exact_contract_survives_only_spacing_and_hex_case(self):
        self.assertTrue(self.decode(('ERC-20 contract · ethereum-mainnet\n'+self.contract).encode(),self.contract))
        self.assertTrue(self.decode(('0x'+self.contract[2:].upper()).encode(),self.contract))
        self.assertTrue(self.decode((self.contract[:22]+' '+self.contract[22:]).encode(),self.contract))

    def test_confusable_characters_are_never_repaired(self):
        for value in [self.contract.replace('1','l',1),self.contract.replace('1','I',1),self.contract.replace('0x','Ox',1)]:
            with self.subTest(value=value):self.assertFalse(self.decode(value.encode(),self.contract))

    def test_partial_longer_prefixed_or_suffixed_contracts_are_rejected(self):
        for value in [self.contract[:-1],self.contract+'0','0'+self.contract,'g'+self.contract,self.contract+'g']:
            with self.subTest(value=value):self.assertFalse(self.decode(value.encode(),self.contract))

    def test_wrong_address_and_ambiguous_multiple_contracts_are_rejected(self):
        self.assertFalse(self.decode((self.contract[:-1]+'8').encode(),self.contract))
        self.assertFalse(self.decode((self.contract+'\n'+self.contract).encode(),self.contract))

    def test_precision_cell_requires_exact_unrestricted_integer_ocr(self):
        header=['5','1','1','1','1','1','90','20','80','14','95','Decimals']
        picture=Image.new('RGB',(220,150),'white')
        with mock.patch.object(subprocess,'check_output',return_value=b'16\n') as decoder:
            self.assertFalse(self.decimal([header],picture,(0,0,220,150),70,'6'))
            self.assertEqual(decoder.call_count,2)
            for call in decoder.call_args_list:self.assertEqual(call.args[0],['tesseract','stdin','stdout','--psm','7'])
        with mock.patch.object(subprocess,'check_output',return_value=b'6\n'):
            self.assertTrue(self.decimal([header],picture,(0,0,220,150),70,'6'))

    def test_precision_cell_without_a_unique_header_never_reaches_ocr(self):
        with mock.patch.object(subprocess,'check_output') as decoder:
            with self.assertRaisesRegex(RuntimeError,'Unique asset precision'):
                self.decimal([],Image.new('RGB',(220,150),'white'),(0,0,220,150),70,'6')
            decoder.assert_not_called()

    def test_contract_block_requires_observed_label_and_bounded_tooltip_fill(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        definition=next(n for n in tree.body if isinstance(n,ast.FunctionDef) and n.name=='evm_contract_tooltip_block')
        scope={'palette':lambda:{'chrome':(237,241,246)}}
        exec(compile(ast.Module(body=[definition],type_ignores=[]),'tooltip-block-helper','exec'),scope)
        block=scope['evm_contract_tooltip_block']
        picture=Image.new('RGB',(400,320),'white')
        ImageDraw.Draw(picture).rectangle((60,150,299,224),fill=(237,241,246))
        def word(text,left):return ['5','1','1','1','1','1',str(left),'167','60','14','95',text]
        rows=[word('ERC-20',75),word('contract',145)]
        captured=block(rows,picture,(0,0,400,320),(100,260))
        self.assertEqual(captured[1],(60,150,300,225))
        self.assertEqual(captured[0].size,(240,75))
        self.assertIsNone(block(rows+rows,picture,(0,0,400,320),(100,260)))
        rows[0][11]='ERC2O'
        self.assertIsNone(block(rows,picture,(0,0,400,320),(100,260)))
        with self.assertRaisesRegex(RuntimeError,'owned bounds'):
            block(rows,picture,(0,0,401,320),(100,260))


class WailsEVMContractDecoder(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('palette','exact_evm_contract_text','evm_contract_address_line','evm_dotted_zero_structure',
               'decode_evm_contract_tooltip','verify_evm_public_contract')
        functions=[node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name in names]
        self.folder=tempfile.TemporaryDirectory(prefix='wallet-public-evm-contract-')
        self.addCleanup(self.folder.cleanup)
        self.report={}
        self.capture=mock.Mock()
        self.block=mock.Mock()
        self.scope={'Image':Image,'ImageOps':ImageOps,'io':io,'time':time,'hashlib':hashlib,'re':re,
                    'subprocess':subprocess,'appearance':{'theme':'light'},'report':self.report,
                    'public_rows':self.capture,'evm_contract_tooltip_block':self.block,
                    'REPORTS':pathlib.Path(self.folder.name),'args':SimpleNamespace(report_name='owned-contract')}
        exec(compile(ast.Module(body=functions,type_ignores=[]),'wails-public-evm-helper','exec'),self.scope)
        self.metadata=json.loads((ROOT/'tests/e2e/fixtures/evm-public-contract.json').read_text())
        self.contract=self.metadata['contract']
        self.fixture=ROOT/'tests/e2e/fixtures'/self.metadata['actualMono']['file']

    def decode(self,picture):
        return self.scope['decode_evm_contract_tooltip'](picture,self.contract,time.monotonic()+10)

    def test_actual_mono_and_proportional_crops_pass_the_complete_combined_decoder(self):
        for kind in ('actualMono','actualProportional'):
            metadata=self.metadata[kind];path=self.fixture.parent/metadata['file']
            with self.subTest(kind=kind):
                self.assertEqual(hashlib.sha256(path.read_bytes()).hexdigest(),metadata['fixtureSHA256'])
                self.report.clear()
                with Image.open(path) as picture:self.assertTrue(self.decode(picture))
                self.assertEqual(self.report['ethereumContractLine']['dottedZeroPrefix'],kind=='actualMono')
                last=self.report['ethereumContractOCR'][-1]
                self.assertEqual((last['region'],last['scale'],last['psm']),('line',4,7) if kind=='actualMono' else ('block',3,6))
                self.assertTrue(all(set(row)=={'region','scale','psm','matched','recognizedBytes','recognizedSHA256'} for row in self.report['ethereumContractOCR']))
        self.assertEqual(list(pathlib.Path(self.folder.name).iterdir()),[])

    def test_complete_decoder_rejects_all_rendered_negative_images(self):
        control=self.metadata['syntheticMono'];path=self.fixture.parent/control['file']
        self.assertEqual(hashlib.sha256(path.read_bytes()).hexdigest(),control['fixtureSHA256'])
        with Image.open(path) as picture:self.assertTrue(self.decode(picture),'negative controls must use a supported positive rendering')
        for name,metadata in self.metadata['negativeFixtures'].items():
            path=self.fixture.parent/name
            with self.subTest(fixture=name):
                self.assertEqual(hashlib.sha256(path.read_bytes()).hexdigest(),metadata['fixtureSHA256'])
                self.report.clear()
                with Image.open(path) as picture:self.assertFalse(self.decode(picture))
                if name.endswith('capital-o-prefix.png'):
                    self.assertFalse(self.report['ethereumContractLine']['dottedZeroPrefix'])
                    self.assertGreater(self.report['ethereumContractLine']['otherDottedZeroGlyphs'],0)
                    self.assertNotIn('ethereumContractOCR',self.report,'structurally contradicted Ox must reject before every OCR mode')

    def test_single_line_decoder_preserves_every_nonwhitespace_byte_and_caps_ocr(self):
        values=((self.contract+'\n',True),('0x'+self.contract[2:].upper(),True),
                (self.contract[:22]+' '+self.contract[22:],True),
                (self.contract.replace('1','l',1),False),(self.contract.replace('1','I',1),False),
                (self.contract.replace('0x','Ox',1),False),('@'+self.contract,False),
                (self.contract+'0',False),('0'+self.contract,False),
                (self.contract+'\n'+self.contract,False))
        for value,expected in values:
            with self.subTest(value=value),mock.patch.object(subprocess,'check_output',side_effect=[b'not a contract\n']*4+[value.encode()]) as decoder:
                with Image.open(self.fixture) as picture:self.assertEqual(self.decode(picture),expected)
                self.assertEqual(decoder.call_count,5)
                self.assertEqual([call.args[0] for call in decoder.call_args_list],
                                 [['tesseract','stdin','stdout','--psm',str(psm)] for psm in (6,6,7,7,7)])
                self.assertTrue(all(0<call.kwargs['timeout']<=10 for call in decoder.call_args_list))
                with Image.open(io.BytesIO(decoder.call_args.kwargs['input'])) as prepared:self.assertEqual(prepared.size,(2784,184))

    def test_address_line_requires_two_complete_unclipped_ink_bands_and_supported_fill(self):
        with Image.open(self.fixture) as source:picture=source.copy()
        captured=self.scope['evm_contract_address_line'](picture)
        self.assertEqual(captured[1],(8,39,680,61))
        variants=[]
        blank=Image.new('L',picture.size,240);variants.append(blank)
        missing=picture.copy();missing.paste(240,(8,35,picture.width-8,65));variants.append(missing)
        third=picture.copy();ImageDraw.Draw(third).rectangle((20,65,80,70),fill=39);variants.append(third)
        clipped=picture.copy();ImageDraw.Draw(clipped).rectangle((1,44,8,55),fill=39);variants.append(clipped)
        wrong_fill=picture.copy();wrong_fill.putpixel((picture.width//2,2),239);variants.append(wrong_fill)
        variants.extend((picture.convert('RGB'),Image.new('L',(711,74),240),Image.new('L',(688,141),240)))
        for variant in variants:
            with self.subTest(size=variant.size,mode=variant.mode):self.assertIsNone(self.scope['evm_contract_address_line'](variant))

    def test_dark_supported_fill_is_normalized_before_structural_observation(self):
        with Image.open(self.fixture) as picture:
            dark=picture.point(lambda value:max(0,min(255,round(25+(240-value)*195/201))))
        self.assertIsNone(self.scope['evm_contract_address_line'](dark),'dark pixels cannot masquerade as Light')
        self.scope['appearance']['theme']='dark'
        captured=self.scope['evm_contract_address_line'](dark)
        self.assertIsNotNone(captured)
        self.assertEqual(self.scope['evm_dotted_zero_structure'](captured[0]),(True,2))

    def glyph(self):
        picture=Image.new('L',(100,24),240)
        draw=ImageDraw.Draw(picture)
        draw.rectangle((5,4,13,18),outline=39,width=2)
        draw.rectangle((8,10,9,11),fill=39)
        return picture

    def test_dotted_zero_requires_a_complete_ring_and_one_detached_enclosed_dot(self):
        self.assertEqual(self.scope['evm_dotted_zero_structure'](self.glyph()),(True,0))
        variants=[]
        opened=self.glyph();ImageDraw.Draw(opened).rectangle((8,3,10,7),fill=240);variants.append(opened)
        hollow=self.glyph();ImageDraw.Draw(hollow).rectangle((8,10,9,11),fill=240);variants.append(hollow)
        outside=hollow.copy();ImageDraw.Draw(outside).rectangle((18,10,19,11),fill=39);variants.append(outside)
        attached=self.glyph();ImageDraw.Draw(attached).rectangle((6,10,9,11),fill=39);variants.append(attached)
        fake=Image.new('L',(100,24),240);ImageDraw.Draw(fake).rectangle((8,10,9,11),fill=39);variants.append(fake)
        extra=self.glyph();extra.putpixel((10,14),39);variants.append(extra)
        clipped=Image.new('L',(100,24),240);clipped.paste(self.glyph(),(-5,0));variants.append(clipped)
        variants.extend((Image.new('L',(695,24),240),Image.new('L',(100,41),240),self.glyph().convert('RGB')))
        for variant in variants:
            with self.subTest(size=variant.size,mode=variant.mode):self.assertFalse(self.scope['evm_dotted_zero_structure'](variant)[0])

    def test_expired_budget_and_ocr_failure_cannot_become_a_match_or_extend_timeout(self):
        with Image.open(self.fixture) as picture,mock.patch.object(subprocess,'check_output') as decoder:
            self.assertFalse(self.scope['decode_evm_contract_tooltip'](picture,self.contract,time.monotonic()-1))
            decoder.assert_not_called()
        for error in (subprocess.TimeoutExpired('tesseract',1),subprocess.CalledProcessError(1,'tesseract')):
            with Image.open(self.fixture) as picture,mock.patch.object(subprocess,'check_output',side_effect=error) as decoder:
                with self.assertRaises(type(error)):self.scope['decode_evm_contract_tooltip'](picture,self.contract,time.monotonic()+.1)
                self.assertLessEqual(decoder.call_args.kwargs['timeout'],.1)
        with mock.patch.object(subprocess,'check_output') as decoder:
            for picture in (Image.new('L',(711,74)),Image.new('L',(688,141)),Image.new('RGB',(688,74))):self.assertFalse(self.decode(picture))
            decoder.assert_not_called()

    def test_only_already_guarded_bounded_public_crop_is_saved_on_failure(self):
        with Image.open(self.fixture) as picture:crop=picture.copy()
        self.capture.return_value=([],Image.new('RGB',(1600,1100)),(80,32,1440,1036))
        self.block.return_value=(crop,(159,543,847,617))
        self.scope['decode_evm_contract_tooltip']=mock.Mock(return_value=False)
        self.scope['time']=SimpleNamespace(monotonic=mock.Mock(side_effect=[0,1,2]),sleep=mock.Mock())
        self.assertIsNone(self.scope['verify_evm_public_contract']((200,647),self.contract,1))
        self.capture.assert_called_once_with(with_picture=True,with_geometry=True)
        files=list(pathlib.Path(self.folder.name).iterdir())
        self.assertEqual([path.name for path in files],['owned-contract-evm-public-contract.png'])
        with Image.open(files[0]) as saved:self.assertEqual(saved.tobytes(),crop.tobytes())
        self.assertEqual(self.report['ethereumContractPublicRegion']['failureArtifactSHA256'],hashlib.sha256(files[0].read_bytes()).hexdigest())
        self.scope['time'].sleep.assert_called_once_with(0)

    def test_private_capture_error_never_creates_a_failure_artifact_even_after_a_public_crop(self):
        private=type('PrivateWindowVisible',(RuntimeError,),{})
        with Image.open(self.fixture) as picture:crop=picture.copy()
        public=([],Image.new('RGB',(1600,1100)),(80,32,1440,1036))
        self.block.return_value=(crop,(159,543,847,617))
        self.scope['decode_evm_contract_tooltip']=mock.Mock(return_value=False)
        self.scope['time']=SimpleNamespace(monotonic=lambda:0,sleep=mock.Mock())
        for observations in ([private('private pixels refused')],[public,private('private pixels refused')]):
            self.capture.side_effect=observations
            with self.assertRaises(private):self.scope['verify_evm_public_contract']((200,647),self.contract,1)
            self.assertEqual(list(pathlib.Path(self.folder.name).iterdir()),[])

    def test_ocr_timeout_keeps_only_guarded_numeric_region_metadata_and_no_new_capture(self):
        with Image.open(self.fixture) as picture:crop=picture.copy()
        self.capture.return_value=([],Image.new('RGB',(1600,1100)),(80,32,1440,1036))
        self.block.return_value=(crop,(159,543,847,617))
        self.scope['decode_evm_contract_tooltip']=mock.Mock(side_effect=subprocess.TimeoutExpired('tesseract',.1))
        with self.assertRaises(subprocess.TimeoutExpired):self.scope['verify_evm_public_contract']((200,647),self.contract,time.monotonic()+.1)
        self.capture.assert_called_once_with(with_picture=True,with_geometry=True)
        self.assertEqual(self.report,{'ethereumContractPublicRegion':{'bounds':[159,543,847,617],'size':[688,74]}})
        self.assertEqual(list(pathlib.Path(self.folder.name).iterdir()),[])


class WailsHostedFontFamilies(unittest.TestCase):
    def test_font_profile_has_no_blanket_family_replacement_and_preserves_monospace(self):
        import xml.etree.ElementTree as ET
        path=ROOT/'tests/e2e/fixtures/hosted-font-families.conf'
        profile=ET.parse(path).getroot()
        for match in profile.findall('match'):
            self.assertTrue(match.findall("test[@name='family']"),'unscoped font replacement can silently turn mono into proportional text')
        env=dict(os.environ,FONTCONFIG_FILE=str(path))
        for family,expected in ((r'sans\-serif','DejaVu Sans'),(r'system\-ui','DejaVu Sans'),
                                (r'ui\-monospace','DejaVu Sans Mono'),(r'SFMono\-Regular','DejaVu Sans Mono'),
                                ('Consolas','DejaVu Sans Mono'),('monospace','DejaVu Sans Mono')):
            with self.subTest(family=family):
                self.assertEqual(subprocess.check_output(['fc-match','-f','%{family}',family],env=env,timeout=5).decode(),expected)




class WailsPrivatePhraseGrid(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        helper=next(n for n in tree.body if isinstance(n,ast.FunctionDef) and n.name=='private_phrase_grid')
        self.colors={'page':(245,247,250),'border':(197,207,219),'button':(233,238,245)}
        self.scope={'palette':lambda:self.colors}
        exec(compile(ast.Module(body=[helper],type_ignores=[]),'private-grid-geometry','exec'),self.scope)
        self.measure=self.scope['private_phrase_grid']

    def fixture(self,width=920,count=12,height=42):
        picture=Image.new('RGB',(width,980),self.colors['page'])
        columns=4 if width>=760 else 3
        cell=(width-52-(columns-1)*8)/columns
        boxes=[]
        for row in range((count+columns-1)//columns):
            for column in range(columns):
                left=int(26+column*(cell+8)+.5)
                right=int(26+(column+1)*cell+column*8+.5)-1
                top=200+row*(height+8)
                box=(left,top,right,top+height-1);boxes.append(box)
                ImageDraw.Draw(picture).rounded_rectangle(box,radius=6,fill=self.colors['button'],outline=self.colors['border'])
        return picture,boxes

    def test_fractional_columns_measure_real_edges_independently_for_twelve_and_twenty_four(self):
        for width in (560,736,760,761,880,881,920,1040):
            for count in (12,24):
                with self.subTest(width=width,count=count):
                    picture,boxes=self.fixture(width,count)
                    cells=self.measure(picture,count)
                    self.assertEqual(len(cells),count)
                    self.assertEqual([(c[0],c[2]-1) for c in cells],[(b[0],b[2]) for b in boxes])
        picture,_=self.fixture()
        self.assertEqual([c[0] for c in self.measure(picture,12)[:4]],[26,245,464,683])

    def test_supported_font_card_heights_and_dark_palette_keep_complete_rows(self):
        for height in (34,42,50):
            picture,_=self.fixture(height=height)
            self.assertEqual(len(self.measure(picture,12)),12)
        self.colors={'page':(16,19,25),'border':(52,60,74),'button':(34,41,51)}
        picture,_=self.fixture(count=24)
        self.assertEqual(len(self.measure(picture,24)),24)

    def test_partial_extra_wrong_palette_and_centered_legacy_panels_are_rejected(self):
        picture,boxes=self.fixture()
        ImageDraw.Draw(picture).rectangle(boxes[-1],fill=self.colors['page'])
        self.assertEqual(self.measure(picture,12),[])
        picture,_=self.fixture(count=24)
        self.assertEqual(self.measure(picture,12),[])
        picture,_=self.fixture()
        self.colors['border']=(100,110,120)
        self.assertEqual(self.measure(picture,12),[])
        self.colors['border']=(197,207,219)
        inner,_=self.fixture(width=880)
        outer=Image.new('RGB',(920,980),self.colors['page']);outer.paste(inner,(20,0))
        self.assertEqual(self.measure(outer,12),[])

    def test_edges_require_both_borders_and_real_button_interiors(self):
        picture,boxes=self.fixture()
        for left,top,right,bottom in boxes:
            ImageDraw.Draw(picture).rectangle((left+1,top+1,right-1,bottom-1),fill=self.colors['page'])
        self.assertEqual(self.measure(picture,12),[])
        picture,boxes=self.fixture()
        for left,top,right,bottom in boxes[::4]:
            ImageDraw.Draw(picture).rectangle((right-1,top,right+1,bottom),fill=self.colors['page'])
        self.assertEqual(self.measure(picture,12),[])

    def test_wrong_count_mode_and_out_of_app_bounds_cannot_supply_cells(self):
        with self.assertRaisesRegex(RuntimeError,'word count'):
            self.measure(Image.new('RGB',(920,650)),13)
        for picture in (Image.new('RGB',(559,650)),Image.new('RGB',(920,249)),Image.new('RGBA',(920,650))):
            self.assertEqual(self.measure(picture,12),[])


class WailsAddressBookPublicObservation(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('public_words_position','address_book_use_matches','address_book_use_position','address_book_recipient_loaded','address_book_composer_cleared','public_status_contains')
        functions=[n for n in tree.body if isinstance(n,ast.FunctionDef) and n.name in names]
        self.capture=mock.Mock()
        self.decoder=mock.Mock(return_value=b'')
        self.scope={'public_rows':self.capture,'palette':lambda:{'input':(255,255,255)},'appearance':{'theme':'light'},'Image':Image,'ImageOps':ImageOps,'io':io,'subprocess':SimpleNamespace(check_output=self.decoder,DEVNULL=subprocess.DEVNULL)}
        exec(compile(ast.Module(body=functions,type_ignores=[]),'address-book-public-helper','exec'),self.scope)
        self.recipient='0x'+'2'*40

    def word(self,text,x,y,line):
        return ['5','1',str(line),'1','1','1',str(x),str(y),'80','14','99',text]

    def recipient_rows(self,value=None,y=546):
        return [self.word('Recipient',143,504,1),self.word('address',232,504,1),self.word(value or self.recipient,155,y,2)]

    def test_recipient_is_exactly_observed_below_its_own_input_label(self):
        self.capture.return_value=self.recipient_rows()
        self.assertTrue(self.scope['address_book_recipient_loaded'](self.recipient))
        self.capture.assert_called_once_with(ocr_scale=1)

    def test_extra_confusable_or_receive_identity_cannot_become_loaded_recipient(self):
        for rows in (self.recipient_rows('0xX'+'2'*40),self.recipient_rows(self.recipient+'2'),self.recipient_rows(y=287),self.recipient_rows('0x'+'3'*40)):
            with self.subTest(rows=rows):
                self.capture.return_value=rows
                self.assertFalse(self.scope['address_book_recipient_loaded'](self.recipient))
        rows=self.recipient_rows();rows[0][11]='Receive';self.capture.return_value=rows
        self.assertFalse(self.scope['address_book_recipient_loaded'](self.recipient))

    def test_use_label_falls_back_to_second_scale_without_repairing_wrong_glyphs(self):
        wrong=[self.word('Yse',900,650,1),self.word('address',950,650,1)]
        exact=[self.word('Use',900,650,1),self.word('address',950,650,1)]
        self.capture.side_effect=[wrong,exact]
        self.assertEqual(self.scope['address_book_use_position'](),(965,657))
        self.assertEqual(self.capture.call_args_list,[mock.call(ocr_scale=1),mock.call(ocr_scale=2)])
        self.capture.side_effect=[wrong,wrong]
        self.assertIsNone(self.scope['address_book_use_position']())

    def test_duplicate_saved_use_controls_cannot_pass_an_identical_retry(self):
        rows=[self.word('Use',900,650,1),self.word('address',950,650,1),self.word('Use',900,720,2),self.word('address',950,720,2)]
        self.capture.return_value=rows
        with self.assertRaisesRegex(RuntimeError,'multiple selectable'):
            self.scope['address_book_use_position']()

    def test_fresh_completed_save_requires_a_blank_composer_in_the_owned_public_field(self):
        picture=Image.new('RGB',(1600,1100),'white')
        rows=[self.word('Name',143,405,1)]
        self.capture.return_value=(rows,picture,(80,32,1440,1036))
        self.assertTrue(self.scope['address_book_composer_cleared']())
        picture.putpixel((160,445),(29,41,56))
        self.assertFalse(self.scope['address_book_composer_cleared']())
        self.capture.return_value=([],picture,(80,32,1440,1036))
        self.assertFalse(self.scope['address_book_composer_cleared']())
        self.capture.return_value=([self.word('Name',143,1050,1)],picture,(80,32,1440,1036))
        with self.assertRaisesRegex(RuntimeError,'owned public bounds'):
            self.scope['address_book_composer_cleared']()

    def test_exact_feedback_is_read_from_owned_footer_instead_of_page_body(self):
        picture=Image.new('RGB',(1600,1100),'white')
        self.capture.return_value=([self.word('Expected feedback.',115,1046,1)],picture,(80,32,1440,1036))
        self.assertTrue(self.scope['public_status_contains']('Expected feedback.'))
        self.decoder.assert_not_called()
        self.capture.return_value=([self.word('Expected feedback.',115,650,1)],picture,(80,32,1440,1036))
        self.assertFalse(self.scope['public_status_contains']('Expected feedback.'))
        self.assertEqual(self.decoder.call_count,2)
        for call in self.decoder.call_args_list:
            self.assertEqual(call.args[0],['tesseract','stdin','stdout','--psm','7'])
            self.assertEqual(call.kwargs['timeout'],10)

    def test_footer_single_line_fallback_requires_exact_unrepaired_message(self):
        picture=Image.new('RGB',(1600,1100),'white')
        self.capture.return_value=([],picture,(80,32,1440,1036))
        self.decoder.side_effect=[b'wrong feedback.\n',b'Expected feedback.\n']
        self.assertTrue(self.scope['public_status_contains']('Expected feedback.'))
        with Image.open(io.BytesIO(self.decoder.call_args.kwargs['input'])) as crop:
            self.assertEqual(crop.size,((1440-42)*2+24,29*2+24))
        self.decoder.side_effect=[b'Expected feedbaek.\n',b'Expected feedbaek.\n']
        self.assertFalse(self.scope['public_status_contains']('Expected feedback.'))
        self.capture.return_value=([],picture,(80,32,1700,1036))
        with self.assertRaisesRegex(RuntimeError,'owned public bounds'):
            self.scope['public_status_contains']('Expected feedback.')

    def test_private_guard_failure_cannot_become_a_public_match(self):
        self.capture.side_effect=RuntimeError('private pixels refused')
        for name,args in (('address_book_use_position',()),('address_book_recipient_loaded',(self.recipient,)),('public_status_contains',('Expected feedback.',))):
            with self.subTest(name=name),self.assertRaisesRegex(RuntimeError,'private pixels'):
                self.scope[name](*args)


class WailsSendAmountGeometry(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('palette','send_amount_geometry','click_disabled_max')
        self.scope={'appearance':{'theme':'light','fontSize':18}}
        exec(compile(ast.Module(body=[n for n in tree.body if isinstance(n,ast.FunctionDef) and n.name in names],type_ignores=[]),'amount-geometry-fixture','exec'),self.scope)
        self.bounds=(0,0,1600,1100)
    def rows(self,value='1.25'):
        def row(word,x,y,w,h):return ['5','1','1','1','1','1',str(x),str(y),str(w),str(h),'99',word]
        return [row('Amount',100,300,65,18),row(value,113,354,36,18),row('Max',1345,354,35,18)]
    def picture(self,shift=0,focused=False,disabled=False,invalid=False):
        colors=self.scope['palette']()
        picture=Image.new('RGB',(1600,1100),colors['surface']);draw=ImageDraw.Draw(picture)
        draw.rectangle((100,340,1320,385),outline=colors['error'] if invalid else colors['primary'] if focused else colors['border'],width=1)
        border=tuple(round(.45*a+.55*b) for a,b in zip(colors['border'],colors['surface'])) if disabled else colors['border']
        draw.rectangle((1330,340+shift,1395,385+shift),fill=colors['disabled'] if disabled else colors['button'],outline=border,width=1)
        return picture
    def test_actual_input_and_button_outlines_require_equal_bottom_edges(self):
        for theme in ('light','dark'):
            self.scope['appearance']['theme']=theme
            for focused in (False,True):
                result=self.scope['send_amount_geometry'](self.rows(),self.picture(focused=focused),self.bounds)
                self.assertEqual(result,{'input':[100,340,1320,385],'max':[1330,340,1395,385],'bottomDifference':0,'sameRow':True})
    def test_disabled_max_retains_complete_distinct_outlines_in_both_themes(self):
        for theme in ('light','dark'):
            self.scope['appearance']['theme']=theme
            with self.subTest(theme=theme):
                result=self.scope['send_amount_geometry'](self.rows(),self.picture(disabled=True),self.bounds)
                self.assertEqual(result['max'],[1330,340,1395,385])
    def test_invalid_amount_feedback_keeps_max_aligned_and_cannot_supply_an_input_outline(self):
        rows=self.rows(value='1e3')
        rows.append(['5','1','2','1','1','1','100','401','500','18','99','Enter a positive decimal amount'])
        result=self.scope['send_amount_geometry'](rows,self.picture(disabled=True,invalid=True),self.bounds,value_text='1e3')
        self.assertEqual(result['bottomDifference'],0)
        self.assertEqual(result['input'],[100,340,1320,385])
        # Simulate the regression: Max is aligned to the error block rather
        # than its input. An explanatory label cannot repair that geometry.
        moved=[list(row) for row in rows];moved[2][7]='405'
        with self.assertRaisesRegex(RuntimeError,'not beside'):
            self.scope['send_amount_geometry'](moved,self.picture(shift=51,disabled=True,invalid=True),self.bounds,value_text='1e3')
    def test_disabled_max_click_uses_fresh_contrast_borders_fill_and_current_owned_window(self):
        desktop=SimpleNamespace(secret_window=mock.Mock(return_value=False),wait=mock.Mock(return_value=(17,'CryptoWallet')),
                                geometry=mock.Mock(return_value=self.bounds),focus=mock.Mock(),click=mock.Mock(),park_pointer=mock.Mock())
        capture=mock.Mock(return_value=(self.rows(),self.picture(disabled=True),self.bounds))
        self.scope.update(desktop=desktop,public_rows=capture,time=SimpleNamespace(sleep=mock.Mock()),
                          PrivateWindowVisible=type('PrivateWindowVisible',(RuntimeError,),{}))
        result=self.scope['click_disabled_max']()
        self.assertEqual(capture.call_args_list,[mock.call(contrast=True,with_picture=True,with_geometry=True)]*2)
        self.assertEqual(result['max'],[1330,340,1395,385])
        desktop.click.assert_called_once_with(1362,362)
        desktop.click.reset_mock()
        for kind in ('enabled','private','moved','clipped','ambiguous'):
            picture=self.picture(disabled=kind!='enabled')
            if kind=='clipped':ImageDraw.Draw(picture).rectangle((1394,340,1396,385),fill=self.scope['palette']()['surface'])
            rows=self.rows()+([self.rows()[2]] if kind=='ambiguous' else [])
            capture.return_value=(rows,picture,self.bounds)
            desktop.secret_window.return_value=kind=='private'
            desktop.geometry.return_value=(0,0,1500,1100) if kind=='moved' else self.bounds
            with self.subTest(kind=kind),self.assertRaises(RuntimeError):self.scope['click_disabled_max']()
            desktop.click.assert_not_called()
        desktop.secret_window.return_value=False;desktop.geometry.return_value=self.bounds
        capture.side_effect=[(self.rows(),self.picture(disabled=True),self.bounds),(self.rows(value='4.56'),self.picture(disabled=True),self.bounds)]
        with self.assertRaisesRegex(RuntimeError,'labels are not unique'):self.scope['click_disabled_max']()
        desktop.click.assert_called_once_with(1362,362)
    def test_max_below_or_unrelated_label_cannot_pass(self):
        rows=self.rows();rows[2][7]='405'
        with self.assertRaisesRegex(RuntimeError,'not beside'):
            self.scope['send_amount_geometry'](rows,self.picture(shift=51),self.bounds)
        for words in (self.rows()+[self.rows()[2]],self.rows()[:2]):
            with self.assertRaisesRegex(RuntimeError,'not unique'):
                self.scope['send_amount_geometry'](words,self.picture(),self.bounds)
    def test_clipped_missing_or_misaligned_control_border_is_rejected(self):
        for picture,bounds in ((self.picture(),(-1,0,1600,1100)),(self.picture().convert('L'),self.bounds),(Image.new('RGB',(1600,1100),'white'),self.bounds),(self.picture(shift=8),self.bounds)):
            with self.subTest(bounds=bounds,mode=picture.mode),self.assertRaises(RuntimeError):
                self.scope['send_amount_geometry'](self.rows(),picture,bounds)


class WailsTONProfileRecovery(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('ton_profile_oracles','ton_recovery_summary_points','ton_recovery_copied_field_matches','ton_recovery_copied_address_matches','confirm_ton_recovery')
        self.scope={'ROOT':ROOT,'hashlib':hashlib,'json':json,'re':re}
        exec(compile(ast.Module(body=[node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name in names],type_ignores=[]),'ton-recovery-observation','exec'),self.scope)
        self.oracle=self.scope['ton_profile_oracles']()
    def rows(self):
        lines=(('Network:','ton-mainnet'),('Index:','0'),('Recovery','profile:','ton-bip39-slip10-v5r1-v1'),('Receiving','address:',self.oracle['legacy0']))
        rows=[]
        for line,words in enumerate(lines,1):
            x=20
            for word,value in enumerate(words,1):
                width=max(8,len(value)*9)
                rows.append(['5','1','1','1',str(line),str(word),str(x),str(40+line*25),str(width),'18','99',value])
                x+=width+8
        return rows
    def test_independent_pinned_sdk_profiles_share_key_but_not_address(self):
        self.assertNotEqual(self.oracle['legacy0'],self.oracle['subwallet42'])
        self.assertRegex(self.oracle['legacy0'],r'^UQ[A-Za-z0-9_-]{46}$')
        with mock.patch.object(pathlib.Path,'read_bytes',return_value=b'{}'),self.assertRaisesRegex(RuntimeError,'oracle changed'):
            self.scope['ton_profile_oracles']()
    def test_public_summary_locator_does_not_need_expected_address(self):
        points=self.scope['ton_recovery_summary_points'](self.rows(),(100,100,1000,350))
        self.assertEqual(points,{'Network':(156,174),'Index':(147,199),'Recovery profile':(156,224),'Receiving address':(160,249)})
    def test_identity_values_are_not_injected_into_ocr_locator(self):
        for old,new in [('ton-mainnet','ton-testnet'),('0','1'),('ton-bip39-slip10-v5r1-v1','ton-bip39-slip10-v5r1-subwallet42-v2')]:
            rows=self.rows()
            for row in rows:
                if row[11]==old:row[11]=new
            with self.subTest(old=old):
                self.assertEqual(len(self.scope['ton_recovery_summary_points'](rows,(100,100,1000,350))),4)
    def test_missing_changed_or_duplicate_public_labels_are_rejected(self):
        rows=self.rows()
        duplicate=[list(row) for row in rows[-3:]]
        for row in duplicate:row[4]='9'
        with self.assertRaises(RuntimeError):self.scope['ton_recovery_summary_points'](rows+duplicate,(100,100,1000,350))
        for index in (0,2,4,7):
            rows=self.rows();rows[index][11]='Other'
            with self.subTest(index=index),self.assertRaises(RuntimeError):
                self.scope['ton_recovery_summary_points'](rows,(100,100,1000,350))
    def test_public_copy_point_cannot_escape_its_owned_dialog_body(self):
        for index,value in ((6,'-1'),(7,'330'),(8,'1200')):
            rows=self.rows();rows[-1][index]=value
            with self.subTest(index=index),self.assertRaises(RuntimeError):
                self.scope['ton_recovery_summary_points'](rows,(100,100,1000,350))
    def test_native_fields_require_exact_network_index_and_profile_without_glyph_repair(self):
        check=self.scope['ton_recovery_copied_field_matches']
        for label,expected,incorrect in (('Network','ton-mainnet',('ton-testnet','TON-mainnet','ton-mainnet-other')),('Index','0',('1','00','O')),('Recovery profile','ton-bip39-slip10-v5r1-v1',('ton-bip39-slip10-v5r1-subwallet42-v2','ton-bip39-slip10-v5rl-vl'))):
            with self.subTest(label=label):
                exact=label+': '+expected
                self.assertTrue(check(exact+'\n',label,expected))
                self.assertTrue(check('No payment.\n'+exact+'\n',label,expected))
                self.assertFalse(check(exact+'\n'+exact,label,expected))
                self.assertFalse(check('Other: '+expected,label,expected))
                for value in incorrect:self.assertFalse(check(label+': '+value,label,expected))
        self.assertFalse(check('Other: 0','Other','0'))
    def test_native_selected_line_or_complete_public_summary_matches_exactly(self):
        value='Receiving address: '+self.oracle['legacy0']
        check=self.scope['ton_recovery_copied_address_matches']
        self.assertTrue(check(value+'\n',self.oracle['legacy0']))
        self.assertTrue(check('Network: ton-mainnet\nIndex: 0\n'+value+'\nNo payment is performed.\n',self.oracle['legacy0']))
    def test_wrong_stale_extended_or_duplicate_native_addresses_cannot_pass(self):
        check=self.scope['ton_recovery_copied_address_matches'];expected=self.oracle['legacy0']
        for value in ('Receiving address: '+self.oracle['subwallet42'],'Receiving address: '+expected+'A','Receiving address: '+expected[:-1]+'0','Address: '+expected,'Receiving address: '+expected+'\n'+self.oracle['subwallet42'],'Receiving address: '+expected+'\nReceiving address: '+expected):
            with self.subTest(length=len(value)):
                self.assertFalse(check(value,expected))
                self.assertFalse(self.scope['ton_recovery_copied_field_matches'](value,'Receiving address',expected))
    def confirmation_scope(self,summary):
        actions=[];rows=self.rows()
        # A confusable OCR glyph must not override the independently copied
        # exact native profile; no expected value enters the geometry locator.
        rows[6][11]='ton-bip39-slip10-v5rl-vl'
        self.scope.update({'report':{},'desktop':SimpleNamespace(wait=lambda *a:(1,'owned'),prompt_geometry=lambda *a:(100,100,1000,350),focus=lambda *a:None,click=lambda *a:actions.append('click'),accept=lambda *a:actions.append('accept'),secret_window=lambda:False),'private_rows':lambda *a:rows,'reset_public_clipboard':lambda:actions.append('sentinel') or 'fresh-public-sentinel','native_copy_shortcut':lambda *a:actions.append('copy'),'clipboard':lambda:summary,'wait':lambda predicate,*a:predicate()})
        return actions
    def test_confirmation_checks_all_exact_native_fields_before_accept_without_retaining_values(self):
        summary='Network: ton-mainnet\nIndex: 0\nRecovery profile: ton-bip39-slip10-v5r1-v1\nReceiving address: '+self.oracle['legacy0']
        actions=self.confirmation_scope(summary)
        self.scope['confirm_ton_recovery']('Add exact TON recovery profile',self.oracle['legacy0'])
        self.assertEqual(actions.count('copy'),4)
        self.assertEqual(actions.count('sentinel'),4)
        self.assertEqual(actions[-1],'accept')
        metadata=self.scope['report']['tonRecoveryConfirmationMetadata'][0]
        self.assertFalse(metadata['ocrIdentityPrefixExact'])
        self.assertEqual(metadata['nativeFieldsExact'],{'Network':True,'Index':True,'Recovery profile':True,'Receiving address':True})
        serialized=json.dumps(self.scope['report'])
        for identity in ('ton-mainnet','ton-bip39-slip10-v5r1-v1',self.oracle['legacy0']):self.assertNotIn(identity,serialized)
    def test_wrong_native_field_or_unexpected_dialog_never_accepts(self):
        summary='Network: ton-mainnet\nIndex: 0\nRecovery profile: ton-bip39-slip10-v5r1-v1\nReceiving address: '+self.oracle['legacy0']
        for old,new in (('ton-mainnet','ton-testnet'),('Index: 0','Index: 1'),('ton-bip39-slip10-v5r1-v1','ton-bip39-slip10-v5rl-vl'),(self.oracle['legacy0'],self.oracle['subwallet42'])):
            actions=self.confirmation_scope(summary.replace(old,new))
            with self.subTest(old=old),self.assertRaisesRegex(RuntimeError,'native public metadata'):
                self.scope['confirm_ton_recovery']('Recover existing TON profile',self.oracle['legacy0'])
            self.assertNotIn('accept',actions)
        with self.assertRaisesRegex(RuntimeError,'Unexpected TON recovery'):
            self.scope['confirm_ton_recovery']('Record recovery phrase',self.oracle['legacy0'])


class WailsExactPhraseObservation(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('exact_phrase_cell','numbered_phrase','valid_mnemonic','record_phrase')
        words=(ROOT/'tests/oracles/bip39/english.txt').read_bytes().splitlines()
        self.scope={'appearance':{'theme':'light'},'word_indices':{word:i for i,word in enumerate(words)},'wordlist_path':ROOT/'tests/oracles/bip39/english.txt','Image':Image,'ImageOps':ImageOps,'io':io,'subprocess':subprocess,'re':re,'hashlib':hashlib,'time':time,'report':{}}
        exec(compile(ast.Module(body=[n for n in tree.body if isinstance(n,ast.FunctionDef) and n.name in names],type_ignores=[]),'exact-public-phrase-fixtures','exec'),self.scope)
        self.public_phrase=b' '.join([b'abandon']*11+[b'about'])
        self.cell=(0,0,220,30)
    def glyph(self,word='ill'):
        from PIL import ImageFont
        font=ImageFont.truetype('/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf',18)
        image=Image.new('RGB',(220,30),(233,238,245));ImageDraw.Draw(image).text((35,3),word,font=font,fill=(29,41,56))
        return image
    def test_public_narrow_word_glyph_is_read_exactly_without_fuzzy_correction(self):
        self.assertTrue(self.scope['exact_phrase_cell'](self.glyph(),self.cell,b'ill'))
        self.assertFalse(self.scope['exact_phrase_cell'](self.glyph(),self.cell,b'all'))
    def test_public_dictionary_word_native_size_supplies_missing_independent_observation(self):
        picture=self.glyph('zoo');original=picture.tobytes()
        executable=ROOT/'.tools/ocr-ubuntu24/bin/tesseract'
        calls=[]
        def decode(command,**options):
            if executable.exists():command=[str(executable),*command[1:]]
            with Image.open(io.BytesIO(options['input'])) as image:calls.append((command[command.index('--psm')+1],image.size))
            return subprocess.check_output(command,**options)
        self.scope['subprocess']=SimpleNamespace(check_output=decode,DEVNULL=subprocess.DEVNULL)
        self.assertTrue(self.scope['exact_phrase_cell'](picture,self.cell,b'zoo'))
        self.assertEqual(picture.tobytes(),original)
        self.assertLessEqual(len(calls),5)
        self.assertFalse(self.scope['exact_phrase_cell'](picture,self.cell,b'all'))
    def test_ambiguous_missing_single_observation_and_cross_word_cannot_pass(self):
        for observations in ([b'ill']*4,[b'ill',b'ill',b'all',b'ill'],[b'bl']*5,[b'ill',b'bl',b'bl',b'bl',b'bl'],[b'all']*4):
            decoder=mock.Mock(side_effect=observations)
            self.scope['subprocess']=SimpleNamespace(check_output=decoder,DEVNULL=subprocess.DEVNULL)
            self.assertEqual(self.scope['exact_phrase_cell'](self.glyph(),self.cell,b'ill'),observations==[b'ill']*4)
            for call in decoder.call_args_list:
                command=call.args[0]
                self.assertIn(str(ROOT/'tests/oracles/bip39/english.txt'),command)
                self.assertNotIn('ill',command)
                self.assertEqual(call.kwargs['timeout'],10)
                self.assertTrue(call.kwargs['input'].startswith(b'\x89PNG'))
    def test_native_size_fallback_preserves_competing_single_invalid_and_wrong_copy_rejections(self):
        for values,accepted in (([b'zo',b'z',b'z',b'zoo',b'zoo'],True),
                                ([b'zo',b'z',b'z',b'zoo',b'zone'],False),
                                ([b'zo',b'z',b'z',b'zoo',b'zz'],False),
                                ([b'zo',b'z',b'z',b'zz',b'zoo'],False),
                                ([b'zoo',b'zoo',b'zone',b'zoo'],False)):
            calls=[]
            def decode(command,**options):
                self.assertNotIn('zoo',command);self.assertNotIn('zone',command)
                with Image.open(io.BytesIO(options['input'])) as image:calls.append(image.size)
                return values[len(calls)-1]
            self.scope['subprocess']=SimpleNamespace(check_output=decode,DEVNULL=subprocess.DEVNULL)
            self.assertEqual(self.scope['exact_phrase_cell'](self.glyph('zoo'),self.cell,b'zoo'),accepted)
            self.assertEqual(len(calls),len(values))
            if len(calls)==5:self.assertEqual(calls[-1],(70,50))
    def test_native_size_fallback_uses_the_original_shared_forty_second_budget(self):
        for seconds,accepted in ((9,True),(10,False)):
            now=[100];self.scope['time']=SimpleNamespace(monotonic=lambda:now[0])
            timeouts=[];values=[b'zo',b'z',b'z',b'zoo',b'zoo']
            def decode(command,**options):
                timeouts.append(options['timeout'])
                delay=3 if len(timeouts)==5 else seconds
                self.assertLessEqual(delay,options['timeout']);now[0]+=delay
                return values[len(timeouts)-1]
            self.scope['subprocess']=SimpleNamespace(check_output=decode,DEVNULL=subprocess.DEVNULL)
            self.assertEqual(self.scope['exact_phrase_cell'](self.glyph('zoo'),self.cell,b'zoo'),accepted)
            self.assertEqual(timeouts,[10,10,10,10,4] if accepted else [10,10,10,10])
            self.assertEqual(now[0]-100,39 if accepted else 40)
    def test_unknown_word_clipped_cell_and_blank_pixels_never_request_ocr(self):
        decoder=mock.Mock();self.scope['subprocess']=SimpleNamespace(check_output=decoder,DEVNULL=subprocess.DEVNULL)
        for picture,cell,word in ((self.glyph(),self.cell,b'notabip39word'),(self.glyph(),(-1,0,220,30),b'ill'),(Image.new('RGB',(220,30),'white'),self.cell,b'ill')):
            self.assertFalse(self.scope['exact_phrase_cell'](picture,cell,word))
        decoder.assert_not_called()
    def test_exact_copied_words_still_require_every_displayed_ordinal(self):
        rows=[]
        for i,word in enumerate(self.public_phrase.split(),1):rows.append(['5','1','1','1','1','1','0','0','10','10','99',str(i)]);rows.append(['5','1','1','1','1','1','0','0','10','10','99',word.decode()])
        self.scope['private_rows']=lambda prefix:rows
        self.assertEqual(self.scope['numbered_phrase'](expected=self.public_phrase),self.public_phrase)
        rows[1][-1]='ability'
        picture=Image.new('RGB',(920,980),'white')
        self.scope['desktop']=SimpleNamespace(wait=lambda *a:(1,'owned'),prompt_geometry=lambda *a:(0,0,920,980),image=lambda:picture)
        self.scope['private_phrase_grid']=lambda p,c:[(i*10,0,i*10+60,30) for i in range(c)]
        observed=[]
        def exact(p,cell,expected):observed.append(expected);return False
        self.scope['exact_phrase_cell']=exact
        with self.assertRaisesRegex(RuntimeError,'no words or pixels retained'):
            self.scope['numbered_phrase'](expected=self.public_phrase)
        self.assertEqual(observed,[b'abandon'])
        self.assertEqual(self.scope['report'],{})
        self.scope['exact_phrase_cell']=lambda p,c,e:True
        self.assertEqual(self.scope['numbered_phrase'](expected=self.public_phrase),self.public_phrase)
        self.assertNotIn('abandon',json.dumps(self.scope['report']))
        self.assertNotIn('about',json.dumps(self.scope['report']))
    def test_invalid_copy_checksum_or_wrong_count_is_rejected_before_pixels(self):
        self.scope['private_rows']=mock.Mock(side_effect=AssertionError('must not inspect pixels for unchecked expected bytes'))
        for value in (None,b' '.join([b'abandon']*12),b'abandon about'):
            with self.assertRaisesRegex(RuntimeError,'independently checked'):
                self.scope['numbered_phrase'](expected=value)
    def test_missing_or_cross_cell_valid_words_cannot_match_the_recorded_phrase(self):
        picture=Image.new('RGB',(920,980),'white')
        self.scope['private_rows']=lambda prefix:[]
        self.scope['desktop']=SimpleNamespace(wait=lambda *a:(1,'owned'),prompt_geometry=lambda *a:(0,0,920,980),image=lambda:picture)
        cells=[(i*60,0,i*60+60,30) for i in range(12)]
        self.scope['private_phrase_grid']=lambda p,c:cells[:-1]
        self.scope['exact_phrase_cell']=lambda p,c,e:True
        with self.assertRaisesRegex(RuntimeError,'11 matched cells'):
            self.scope['numbered_phrase'](expected=self.public_phrase)
        self.scope['private_phrase_grid']=lambda p,c:cells
        displayed=[b'about']+[b'abandon']*11
        self.scope['exact_phrase_cell']=lambda p,c,e:displayed[cells.index(c)]==e
        with self.assertRaisesRegex(RuntimeError,'10 matched cells') as failure:
            self.scope['numbered_phrase'](expected=self.public_phrase)
        for word in ('abandon','about'):
            self.assertNotIn(word,str(failure.exception));self.assertNotIn(word,json.dumps(self.scope['report']))
    def test_setup_uses_fresh_copy_before_independent_visual_check_and_go_challenge(self):
        order=[]
        self.scope['desktop']=SimpleNamespace(dialog_title=lambda title:True,accept=lambda title:order.append('accept'),wait=lambda *a:None,inputs=lambda *a:order.append('challenge'))
        self.scope['reset_public_clipboard']=lambda:order.append('sentinel') or 'fresh-public-sentinel'
        self.scope['private_click']=lambda *a:order.append('copy')
        self.scope['clipboard']=lambda:order.append('clipboard') or self.public_phrase.decode()
        self.scope['wait']=lambda predicate:predicate()
        self.scope['numbered_phrase']=lambda **kw:order.append('visible') or kw['expected']
        self.assertEqual(self.scope['record_phrase'](),self.public_phrase)
        self.assertEqual(order[:4],['sentinel','copy','clipboard','visible'])
        self.assertEqual(order[4:],['accept','challenge','accept'])


class WailsReceiveQR(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('receive_address_label','receive_dialog_rows','receive_close_button','receive_dialog_observation','receive_qr_campaign','address_phrase_bounds','public_icon_rectangles','palette')
        self.scope={'appearance':{'theme':'light'},'re':re,'io':io,'Image':Image,'ImageOps':ImageOps,'report':{}}
        exec(compile(ast.Module(body=[node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name in names],type_ignores=[]),'receive-qr-controls','exec'),self.scope)
        self.bounds=(80,100,900,650)
    def row(self,text,x,y,width=70):
        return ['5','1','1','1','1','1',str(x),str(y),str(width),'18','99',text]
    def fixture(self):
        rows=[self.row('Verify',150,150),self.row('receive',230,150),self.row('address',310,150),
              self.row('Receive',150,400,75),self.row('address',235,400,80),
              self.row('0x'+'1'*40,150,440,600),self.row('Network:',150,530,90),self.row('Ethereum',250,530,100),
              self.row('Close',850,700,50)]
        colors=self.scope['palette']();picture=Image.new('RGB',(1600,1100),colors['surface'])
        ImageDraw.Draw(picture).rounded_rectangle((825,688,925,735),radius=7,fill=colors['primary'],outline=colors['primary'])
        return rows,picture
    def test_qr_dialog_has_a_standalone_body_address_and_one_close_without_internal_copy(self):
        for theme in ('light','dark'):
            self.scope['appearance']['theme']=theme;rows,picture=self.fixture()
            observation=self.scope['receive_dialog_observation'](rows,picture,self.bounds)
            self.assertEqual(observation['closeLabel'],[850,700,900,718])
            self.assertEqual(observation['bodyAddressLabel'],[150,400,315,418])
            self.assertEqual(observation['closeButton'],[825,688,926,736])
            self.assertTrue(observation['internalCopyAbsent']);self.assertTrue(observation['cancelAndDoneAbsent'])
            self.assertNotIn('0x',json.dumps(observation))
    def test_removed_copy_icon_extra_footer_actions_and_duplicate_close_are_rejected(self):
        rows,picture=self.fixture()
        for word in ('Copy','Cancel','Done','Close'):
            with self.subTest(word=word),self.assertRaisesRegex(RuntimeError,'removed|one complete Close'):
                self.scope['receive_dialog_observation'](rows+[self.row(word,680,700,70)],picture,self.bounds)
        colors=self.scope['palette']()
        ImageDraw.Draw(picture).rounded_rectangle((830,430,871,471),radius=7,fill=colors['button'],outline=colors['border'])
        with self.assertRaisesRegex(RuntimeError,'internal icon'):
            self.scope['receive_dialog_observation'](rows,picture,self.bounds)
    def test_extra_icon_outside_the_measured_close_fill_remains_rejected(self):
        rows,picture=self.fixture();colors=self.scope['palette']()
        ImageDraw.Draw(picture).rounded_rectangle((700,688,741,729),radius=7,fill=colors['button'],outline=colors['border'])
        with self.assertRaisesRegex(RuntimeError,'internal icon'):
            self.scope['receive_dialog_observation'](rows,picture,self.bounds)
    def test_close_fill_cannot_be_missing_clipped_or_cover_the_entire_footer(self):
        rows,picture=self.fixture();label=(850,700,900,718)
        for invalid in (Image.new('RGB',(1600,1100),'white'),Image.new('RGB',(1600,1100),self.scope['palette']()['primary'])):
            with self.subTest(),self.assertRaisesRegex(RuntimeError,'fill|geometry'):
                self.scope['receive_close_button'](invalid,self.bounds,label)
    def test_title_only_wrapped_or_duplicate_body_labels_do_not_authorize_receive_selection(self):
        rows,_=self.fixture()
        for changed in (rows[:3]+rows[5:],rows+[self.row('Receive',150,600,75),self.row('address',235,600,80)]):
            with self.subTest(rows=len(changed)),self.assertRaisesRegex(RuntimeError,'body label'):
                self.scope['receive_address_label'](changed,self.bounds)
    def footer_decoder(self,footers,body_footer=()):
        calls=[]
        def decode(command,**options):
            mode=int(command[4]);calls.append(mode)
            self.assertEqual(command,['tesseract','stdin','stdout','--psm',str(mode),'tsv'])
            self.assertEqual(options['timeout'],20)
            with Image.open(io.BytesIO(options['input'])) as image:
                self.assertEqual(image.size,(2700,1950) if mode==6 else (3600,400))
            tokens=[('Receive',70,300,75,18),('address',155,300,80,18),('PRIVATE_FULL_FRAME_CANARY',70,340,200,18),*body_footer] if mode==6 else footers[mode]
            scale=3 if mode==6 else 4
            return ('header\n'+'\n'.join('\t'.join(['5','1','1','1','1','1',str(x*scale),str(y*scale),str(w*scale),str(h*scale),'99',text]) for text,x,y,w,h in tokens)+'\n').encode()
        self.scope['subprocess']=SimpleNamespace(check_output=mock.Mock(side_effect=decode),DEVNULL=subprocess.DEVNULL)
        return calls
    def test_footer_ocr_uses_one_immutable_frame_and_exact_crop_coordinates_without_retaining_raw_text(self):
        calls=self.footer_decoder({11:[('Close',770,50,50,18)]})
        _,picture=self.fixture();rows=self.scope['receive_dialog_rows'](picture,self.bounds)
        self.assertEqual(calls,[6,11]);self.assertEqual(self.scope['address_phrase_bounds']('Close',rows),[(850,700,900,718)])
        self.assertNotIn('PRIVATE_FULL_FRAME_CANARY',json.dumps(self.scope['report']))
        self.assertEqual(self.scope['report']['receiveFooterOCR'][0]['bounds'],[80,650,900,100])
    def test_footer_single_line_retry_never_hides_duplicate_or_removed_actions(self):
        _,picture=self.fixture()
        calls=self.footer_decoder({11:[('Cancel',620,50,70,18)],7:[('Close',770,50,50,18)]})
        rows=self.scope['receive_dialog_rows'](picture,self.bounds)
        self.assertEqual(calls,[6,11,7])
        with self.assertRaisesRegex(RuntimeError,'removed'):
            self.scope['receive_dialog_observation'](rows,picture,self.bounds)
    def test_full_frame_forbidden_or_duplicate_footer_evidence_survives_the_cropped_pass(self):
        _,picture=self.fixture()
        self.footer_decoder({11:[('Close',770,50,50,18)]},[('Cancel',620,600,70,18)])
        rows=self.scope['receive_dialog_rows'](picture,self.bounds)
        with self.assertRaisesRegex(RuntimeError,'removed'):
            self.scope['receive_dialog_observation'](rows,picture,self.bounds)
        self.footer_decoder({11:[('Close',770,50,50,18)]},[('Close',620,600,50,18),('Close',770,600,50,18)])
        with self.assertRaisesRegex(RuntimeError,'multiple Close'):
            self.scope['receive_dialog_rows'](picture,self.bounds)
        self.footer_decoder({11:[('Close',770,50,50,18)]},[('Close',770,600,50,18)])
        rows=self.scope['receive_dialog_rows'](picture,self.bounds)
        self.assertEqual(len(self.scope['address_phrase_bounds']('Close',rows)),1)
        calls=self.footer_decoder({11:[('Close',620,50,50,18),('Close',770,50,50,18)]})
        rows=self.scope['receive_dialog_rows'](picture,self.bounds)
        self.assertEqual(calls,[6,11])
        with self.assertRaisesRegex(RuntimeError,'one complete Close'):
            self.scope['receive_dialog_observation'](rows,picture,self.bounds)
    def test_footer_ocr_rejects_crop_escape_and_timeout_propagates_without_private_payload(self):
        _,picture=self.fixture();self.footer_decoder({11:[('Close',880,50,50,18)]})
        with self.assertRaisesRegex(RuntimeError,'immutable crop'):
            self.scope['receive_dialog_rows'](picture,self.bounds)
        self.scope['subprocess'].check_output.side_effect=subprocess.TimeoutExpired('tesseract',20)
        with self.assertRaises(subprocess.TimeoutExpired):self.scope['receive_dialog_rows'](picture,self.bounds)
        self.assertNotIn('PRIVATE_FULL_FRAME_CANARY',json.dumps(self.scope['report']))
    def raw_box_decoder(self,mode,boxes):
        self.footer_decoder({11:[('Close',770,50,50,18)]})
        decode=self.scope['subprocess'].check_output.side_effect
        def with_raw_boxes(command,**options):
            result=decode(command,**options)
            if int(command[4])==mode:
                result+=('\n'.join('\t'.join(['5','1','1','1','1','1',*[str(value) for value in box],'99','PUBLIC_QR_FRAGMENT']) for box in boxes)+'\n').encode()
            return result
        self.scope['subprocess'].check_output.side_effect=with_raw_boxes
    def test_receive_ocr_preserves_contained_subpixel_boxes_and_fractional_endpoints(self):
        _,picture=self.fixture()
        for mode,raw,expected in ((6,(210,1020,1,54),(150,440,1,18)),
                                  (6,(211,302,2,2),(150,200,1,2)),
                                  (6,(212,305,5,5),(150,201,3,3)),
                                  (11,(211,202,1,2),(132,700,1,1))):
            with self.subTest(mode=mode,raw=raw):
                self.raw_box_decoder(mode,[raw])
                rows=self.scope['receive_dialog_rows'](picture,self.bounds)
                fragment=[row for row in rows if row[11]=='PUBLIC_QR_FRAGMENT']
                self.assertEqual(len(fragment),1)
                self.assertEqual(tuple(int(fragment[0][index]) for index in (6,7,8,9)),expected)
                self.assertNotIn('PUBLIC_QR_FRAGMENT',json.dumps(self.scope['report']))
    def test_receive_ocr_rejects_raw_crop_escape_hidden_by_downscaling(self):
        _,picture=self.fixture()
        for mode,raw in ((6,(2698,1020,3,54)),(6,(210,1948,54,3)),
                         (11,(3597,200,4,72)),(11,(210,397,72,4)),
                         (6,(-1,30,1,54)),(6,(210,30,0,54)),(11,(210,30,72,0))):
            with self.subTest(mode=mode,raw=raw):
                self.raw_box_decoder(mode,[raw])
                with self.assertRaisesRegex(RuntimeError,'immutable crop'):
                    self.scope['receive_dialog_rows'](picture,self.bounds)
                self.assertNotIn('PUBLIC_QR_FRAGMENT',json.dumps(self.scope['report']))
    def test_actual_sparse_green_close_footer_is_decoded_from_the_bounded_owned_frame(self):
        from PIL import ImageFont
        _,picture=self.fixture();font=ImageFont.truetype('/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf',18)
        draw=ImageDraw.Draw(picture);draw.text((150,400),'Receive address',font=font,fill='black')
        draw.text((852,700),'Close',font=font,fill='white')
        self.scope['subprocess']=subprocess
        rows=self.scope['receive_dialog_rows'](picture,self.bounds)
        self.assertEqual(len(self.scope['address_phrase_bounds']('Close',rows)),1)
        # White glyphs inside the filled button may look like smaller icon
        # borders. Only the whole connected Close fill can exclude them.
        observation=self.scope['receive_dialog_observation'](rows,picture,self.bounds)
        self.assertEqual(observation['closeButton'],[825,688,926,736])
    def campaign_scope(self,overview=False,visible='Receive address Send'):
        sentinel='public-fresh-receive-sentinel'
        desktop=SimpleNamespace(wait=mock.Mock(return_value=(17,'owned')),prompt_geometry=lambda _:self.bounds,
                                image=lambda:Image.new('RGB',(1600,1100)),secret_window=mock.Mock(return_value=False),
                                geometry=lambda _:self.bounds,focus=mock.Mock(),click=mock.Mock(),park_pointer=mock.Mock(),
                                accept=mock.Mock(),key=mock.Mock())
        desktop.dialog_capture=mock.Mock(return_value=(17,Image.new('RGB',(1600,1100)),self.bounds))
        desktop.assert_dialog_owner=mock.Mock()
        report={}
        self.scope.update(desktop=desktop,report=report,stage=mock.Mock(),passed=mock.Mock(),
                          reset_public_clipboard=mock.Mock(return_value=sentinel),clipboard=mock.Mock(return_value=sentinel),
                          click=mock.Mock(),private_primary=mock.Mock(),private_rows=mock.Mock(return_value=[]),
                          dialog_heading_matches=mock.Mock(return_value=True),receive_dialog_rows=mock.Mock(return_value=[]),
                          receive_dialog_observation=mock.Mock(side_effect=lambda *args:{}),selected_address_copy=mock.Mock(),
                          public_rows=mock.Mock(return_value=([],object(),self.bounds)),main_row_copy_target=mock.Mock(return_value=(900,500)),
                          account_overview_visible=mock.Mock(return_value=overview),wallet_page_visible=mock.Mock(return_value=not overview),
                          wait=mock.Mock(side_effect=lambda predicate,seconds:predicate()),text=mock.Mock(return_value=visible))
        return desktop,report
    def test_close_and_escape_use_the_owned_qr_view_without_any_internal_copy_request(self):
        desktop,report=self.campaign_scope()
        self.scope['clipboard'].side_effect=['public-fresh-receive-sentinel','0x'+'1'*40]*2
        self.scope['receive_qr_campaign']('0x'+'1'*40,select_address=True)
        self.assertEqual(self.scope['click'].call_args_list,[mock.call('Receive QR')]*2)
        desktop.accept.assert_called_once_with('Verify receive address');desktop.key.assert_called_once_with('Escape')
        self.assertEqual(self.scope['selected_address_copy'].call_args_list,[mock.call('receive','0x'+'1'*40)]*2)
        self.assertEqual([item['dismissal'] for item in report['receiveQR']],['Close','Escape'])
        self.assertTrue(all(item['normalDismissal'] for item in report['receiveQR']))
    def test_overview_campaign_requests_the_measured_qr_icon_and_retains_its_overview(self):
        desktop,report=self.campaign_scope(overview=True)
        self.scope['receive_qr_campaign']('0x'+'1'*40,overview=True)
        self.assertEqual(self.scope['main_row_copy_target'].call_args_list,[mock.call([],mock.ANY,self.bounds,action='qr')]*2)
        self.scope['click'].assert_not_called();self.assertEqual(desktop.click.call_count,2)
        self.assertTrue(all(item['view']=='overview' for item in report['receiveQR']))
    def test_operation_errors_and_unexpected_clipboard_changes_cannot_be_reported_as_normal_dismissal(self):
        _,report=self.campaign_scope(visible='REQUEST_DENIED Operation failed')
        with self.assertRaisesRegex(RuntimeError,'operation error'):self.scope['receive_qr_campaign']()
        self.assertNotIn('receiveQR',report)
    def test_changed_capture_owner_or_geometry_cannot_authorize_dismissal(self):
        desktop,report=self.campaign_scope();desktop.dialog_capture.return_value=(18,object(),self.bounds)
        with self.assertRaisesRegex(RuntimeError,'immutable capture'):self.scope['receive_qr_campaign']()
        desktop.accept.assert_not_called();desktop.key.assert_not_called()
        desktop,report=self.campaign_scope();desktop.prompt_geometry=lambda _: (81,100,900,650)
        with self.assertRaisesRegex(RuntimeError,'before dismissal'):self.scope['receive_qr_campaign']()
        desktop.accept.assert_not_called();desktop.key.assert_not_called()
        _,report=self.campaign_scope();self.scope['clipboard'].return_value='unexpected-public-value'
        with self.assertRaisesRegex(RuntimeError,'clipboard'):self.scope['receive_qr_campaign']()
        self.assertNotIn('receiveQR',report)
        _,report=self.campaign_scope()
        self.scope['clipboard'].side_effect=['public-fresh-receive-sentinel','unexpected-after-close']
        with self.assertRaisesRegex(RuntimeError,'Dismissing.*clipboard'):
            self.scope['receive_qr_campaign']('0x'+'1'*40,select_address=True)
        self.assertNotIn('receiveQR',report)

class WailsIconControls(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('address_action_pair','palette','public_icon_rectangles','address_icon_target','address_phrase_bounds','utility_icon_targets','wallet_page_visible','account_overview_headers','account_overview_visible','public_words_position','history_icon_targets','settings_subtab_rows','click_settings_subtab','dismiss_receive_copy_hover','wait')
        self.scope={'appearance':{'theme':'light'},'re':re}
        exec(compile(ast.Module(body=[node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name in names],type_ignores=[]),'observed-public-icons','exec'),self.scope)
        self.geometry=(80,32,1440,1036)
    def word(self,value,x,y,width=100):
        return ['5','1','1','1','1','1',str(x),str(y),str(width),'18','99',value]
    def picture(self,rectangles):
        colors=self.scope['palette']()
        picture=Image.new('RGB',(1600,1100),colors['surface'])
        for rect in rectangles:
            ImageDraw.Draw(picture).rounded_rectangle(rect,radius=7,fill=colors['button'],outline=colors['border'])
        return picture
    def test_complete_rectangles_are_remeasured_for_light_and_dark_controls(self):
        for theme in ('light','dark'):
            self.scope['appearance']['theme']=theme
            for rect in ((1010,280,1051,321),(850,610,883,643)):
                with self.subTest(theme=theme,rect=rect):
                    actual=self.scope['public_icon_rectangles'](self.picture([rect]),(800,250,1200,680))
                    self.assertEqual(actual,[rect])
    def test_neighboring_address_field_cannot_widen_copy_into_the_qr_button(self):
        rows=[self.word('Receive',159,385,75),self.word('address',244,385,65)]
        field=(140,365,1354,421);copy=(1365,379,1406,420);qr=(1417,379,1458,420)
        picture=self.picture([field,copy,qr])
        self.assertEqual(self.scope['address_icon_target'](rows,picture,self.geometry),((1385,399),copy))
        self.assertEqual(self.scope['address_icon_target'](rows,picture,self.geometry,'qr'),((1437,399),qr))
    def test_fill_only_and_clipped_or_overwide_controls_cannot_supply_a_target(self):
        colors=self.scope['palette']()
        picture=self.picture([(1010,280,1151,321)])
        ImageDraw.Draw(picture).rounded_rectangle((850,280,891,321),radius=7,fill=colors['button'])
        self.assertEqual(self.scope['public_icon_rectangles'](picture,(800,250,1200,400)),[])
        with self.assertRaisesRegex(RuntimeError,'owned public capture'):
            self.scope['public_icon_rectangles'](picture,(-1,250,1200,400))
    def test_address_icon_is_bound_to_its_unique_public_label_and_complete_button(self):
        rows=[self.word('Receive',150,280,75),self.word('address',235,280,75)]
        picture=self.picture([(1010,268,1051,309),(1060,268,1101,309)])
        self.assertEqual(self.scope['address_icon_target'](rows,picture,self.geometry),((1030,288),(1010,268,1051,309)))
        self.assertEqual(self.scope['address_icon_target'](rows,picture,self.geometry,'qr'),((1080,288),(1060,268,1101,309)))
        with self.assertRaisesRegex(RuntimeError,'not uniquely identified'):
            self.scope['address_icon_target'](rows+rows,picture,self.geometry)
        ImageDraw.Draw(picture).rounded_rectangle((1140,268,1181,309),radius=7,fill=self.scope['palette']()['button'],outline=self.scope['palette']()['border'])
        with self.assertRaisesRegex(RuntimeError,'not uniquely identified'):
            self.scope['address_icon_target'](rows,picture,self.geometry)
    def test_removed_internal_receive_copy_row_cannot_authorize_an_icon_click(self):
        rows=[self.word('Receive',150,240,75),self.word('address',235,240,75)]
        picture=self.picture([(1010,268,1051,309)])
        with self.assertRaisesRegex(RuntimeError,'not uniquely identified'):
            self.scope['address_icon_target'](rows,picture,self.geometry)
    def test_copy_icon_with_top_border_clipped_by_wallet_tabs_cannot_supply_input(self):
        rows=[self.word('Receive',150,162,75),self.word('address',235,162,75)]
        picture=self.picture([(1010,155,1051,196)])
        ImageDraw.Draw(picture).rectangle((80,32,1519,160),fill=self.scope['palette']()['chrome'])
        with self.assertRaisesRegex(RuntimeError,'not uniquely identified'):
            self.scope['address_icon_target'](rows,picture,self.geometry)

    def test_title_words_cannot_authorize_a_header_icon_pair_on_another_baseline(self):
        rows=[self.word('Verify',150,180,70),self.word('receive',230,180,75),self.word('address',315,180,80),
              self.word('Receive',150,500,75),self.word('address',235,500,75)]
        picture=self.picture([(1010,488,1051,529),(1060,488,1101,529)])
        self.assertEqual(self.scope['address_icon_target'](rows,picture,self.geometry),((1030,508),(1010,488,1051,529)))

    def test_header_utilities_require_four_actual_buttons_in_a_row(self):
        rows=[self.word('CryptoWallet',150,55,140)]
        rects=[(1200,43,1241,84),(1260,43,1301,84),(1320,43,1361,84),(1380,43,1421,84)]
        self.assertEqual(self.scope['utility_icon_targets'](rows,self.picture(rects),self.geometry),dict(zip(('Exchange','Address book','Lock wallet','Settings'),rects)))
        with self.assertRaisesRegex(RuntimeError,'exactly four'):
            self.scope['utility_icon_targets'](rows,self.picture(rects[:2]),self.geometry)
    def test_selected_utility_retains_its_independently_colored_border_in_both_themes(self):
        rows=[self.word('CryptoWallet',150,55,140)]
        rects=[(1200,43,1241,84),(1260,43,1301,84),(1320,43,1361,84),(1380,43,1421,84)]
        for theme in ('light','dark'):
            self.scope['appearance']['theme']=theme
            colors=self.scope['palette']()
            for selected in rects:
                picture=self.picture(rects)
                ImageDraw.Draw(picture).rounded_rectangle(selected,radius=7,fill=colors['selected'],outline=colors['selectedBorder'])
                with self.subTest(theme=theme,selected=selected):
                    self.assertEqual(self.scope['utility_icon_targets'](rows,picture,self.geometry),dict(zip(('Exchange','Address book','Lock wallet','Settings'),rects)))

    def test_history_controls_are_two_measured_icons_after_the_section_heading(self):
        rows=[self.word('Transaction',150,550,120),self.word('history',280,550,80)]
        rects=[(390,538,431,579),(450,538,491,579)]
        self.assertEqual(self.scope['history_icon_targets'](rows,self.picture(rects),self.geometry),dict(zip(('Refresh history','History information'),rects)))
        with self.assertRaisesRegex(RuntimeError,'complete Refresh and Info'):
            self.scope['history_icon_targets'](rows,self.picture(rects[:1]),self.geometry)
    def settings_rows(self):
        return [self.word(title,150+index*160,230,130) for index,title in enumerate(('Wallet','Networks','Exchange','Appearance'))]
    def test_settings_subtab_locator_excludes_repeated_exchange_words_in_page_prose(self):
        rows=self.settings_rows()+[self.word('Exchange',150,500),self.word('Wallet',150,600)]
        actual=self.scope['settings_subtab_rows'](rows,self.geometry)
        self.assertEqual(actual,{row[11]:row for row in self.settings_rows()})
    def test_settings_subtabs_require_a_complete_unique_ordered_navigation_row(self):
        rows=self.settings_rows()
        for bad in (rows[:-1],rows+[self.word('Exchange',900,230)],rows[::-1][1:]):
            with self.subTest(bad=bad),self.assertRaisesRegex(RuntimeError,'uniquely visible'):
                self.scope['settings_subtab_rows'](bad,self.geometry)
        shifted=[list(row) for row in rows];shifted[2][7]='210'
        with self.assertRaisesRegex(RuntimeError,'share a navigation row'):
            self.scope['settings_subtab_rows'](shifted,self.geometry)
        swapped=[list(row) for row in rows];swapped[1][6],swapped[2][6]=swapped[2][6],swapped[1][6]
        with self.assertRaisesRegex(RuntimeError,'order was ambiguous'):
            self.scope['settings_subtab_rows'](swapped,self.geometry)
    def test_nested_wallet_tabs_shift_settings_row_without_authorizing_later_prose(self):
        rows=[list(row) for row in self.settings_rows()]
        for row in rows:row[7]='303'
        prose=[self.word('Wallet',150,371),self.word('Exchange',150,500)]
        actual=self.scope['settings_subtab_rows'](rows+prose,self.geometry)
        self.assertEqual(actual,{row[11]:row for row in rows})
        repeat=[list(row) for row in rows]
        for row in repeat:row[7]='410'
        with self.assertRaisesRegex(RuntimeError,'uniquely visible'):
            self.scope['settings_subtab_rows'](rows+repeat,self.geometry)
    def test_settings_navigation_clicks_the_observed_label_and_rejects_geometry_drift(self):
        self.scope['public_rows']=mock.Mock(return_value=(self.settings_rows(),object(),self.geometry))
        desktop=SimpleNamespace(secret_window=mock.Mock(return_value=False),wait=mock.Mock(return_value=(1,'CryptoWallet')),
                                geometry=mock.Mock(return_value=self.geometry),focus=mock.Mock(),click=mock.Mock(),park_pointer=mock.Mock())
        self.scope.update(desktop=desktop,time=SimpleNamespace(sleep=mock.Mock()),PrivateWindowVisible=type('PrivateWindowVisible',(RuntimeError,),{}))
        self.scope['click_settings_subtab']('Exchange')
        desktop.click.assert_called_once_with(535,239)
        desktop.click.reset_mock();desktop.geometry.return_value=(20,32,1440,1036)
        with self.assertRaisesRegex(RuntimeError,'window moved before input'):
            self.scope['click_settings_subtab']('Exchange')
        desktop.click.assert_not_called()

    def hover_scope(self,windows):
        clock=SimpleNamespace(now=0)
        clock.monotonic=lambda:clock.now
        clock.sleep=lambda seconds:setattr(clock,'now',clock.now+seconds)
        desktop=SimpleNamespace(park_pointer=mock.Mock(),windows=mock.Mock(return_value=windows),assert_dialog_owner=mock.Mock())
        self.scope.update(desktop=desktop,time=clock,app=None,report={})
        return desktop
    def test_receive_copy_parks_then_observes_tooltip_disappear_before_strict_owner_check(self):
        main=[(17,'CryptoWallet')]
        desktop=self.hover_scope(main)
        events=[]
        desktop.park_pointer.side_effect=lambda:events.append('park')
        states=iter([main+[(18,'cryptowallet')],main])
        def windows():
            value=next(states);events.append('windows:'+str(len(value)));return value
        desktop.windows.side_effect=windows
        desktop.assert_dialog_owner.side_effect=lambda window:events.append('strict:'+str(window))
        self.scope['dismiss_receive_copy_hover'](17)
        self.assertEqual(events,['park','windows:2','windows:1','strict:17'])
    def test_unrelated_or_persistent_tooltip_windows_cannot_be_ignored(self):
        for windows in ([(17,'CryptoWallet'),(18,'Unrelated')],[(18,'CryptoWallet')]):
            desktop=self.hover_scope(windows)
            with self.subTest(windows=windows),self.assertRaisesRegex(RuntimeError,'bounded deadline'):
                self.scope['dismiss_receive_copy_hover'](17)
            desktop.assert_dialog_owner.assert_not_called()
    def test_tooltip_disappearance_does_not_bypass_the_same_process_identity_guard(self):
        desktop=self.hover_scope([(17,'CryptoWallet')])
        desktop.assert_dialog_owner.side_effect=RuntimeError('foreign application process')
        with self.assertRaisesRegex(RuntimeError,'foreign application process'):
            self.scope['dismiss_receive_copy_hover'](17)
        desktop.assert_dialog_owner.assert_called_once_with(17)

    def test_wallet_marker_uses_owned_address_label_and_excludes_overview(self):
        rows=[self.word('Receive',150,280,75),self.word('address',235,280,75)]
        self.assertTrue(self.scope['wallet_page_visible'](rows))
        headers=[*wallet_header_fixture(200,150)]
        self.assertFalse(self.scope['wallet_page_visible'](headers+rows))
        self.assertTrue(self.scope['account_overview_visible'](headers))
        self.assertFalse(self.scope['account_overview_visible'](headers+headers))
        self.assertFalse(self.scope['account_overview_visible']([self.word('Account',150,200,75),self.word('group',235,200,75)]+rows))



class WailsExchangeStepNavigation(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('exchange_step_target','click_exchange_step','exchange_public_field','public_label_boxes','exchange_inventory_headers','exchange_balance_headers','exchange_balance_caption','exchange_balance_refresh_above','exchange_deposit_inventory_evidence','exchange_public_frame_contrast_rows','exchange_selection_instructions_absent','exchange_unselected_withdrawal','exchange_disconnected_context','retain_exchange_control_failure','blur_exchange_deposit_amount','exchange_transfer_geometry','exchange_zero_filter_state','observe_exchange_zero_filter_toggle','click_unverified_exchange_move','observe_exchange_inventory','account_overview_headers','address_phrase_bounds','exchange_return_visibility','observe_exchange_return','exchange_scroll_return_campaign','exchange_automatic_swap_focused_campaign','exchange_automatic_swap_campaign','automatic_swap_unexpected_result')
        self.scope={'re':re,'Image':Image,'ImageOps':ImageOps,'io':io,'appearance':{'theme':'light'}}
        exec(compile(ast.Module(body=[n for n in tree.body if isinstance(n,ast.FunctionDef) and n.name in names],type_ignores=[]),'exchange-step-navigation','exec'),self.scope)
        self.bounds=(80,32,1440,1036)
    def row(self,text,x,y,width=70):
        return ['5','1','1','1','1','1',str(x),str(y),str(width),'22','99',text]
    def fixture(self,separator='→'):
        rows=[self.row('Bybit',140,240,65),self.row('Exchange',218,240,120),
              self.row('Connect',140,420,80),self.row('your',230,420,50),self.row('Bybit',290,420,65),self.row('account',365,420,90),self.row('in',465,420,25),self.row('Settings',500,420,100),
              self.row('Deposit',180,320,90),self.row('Funding',400,320,90),self.row(separator,496,320,20),self.row('Unified',525,320,90),
              self.row('Swap',725,320,70),self.row('Unified',925,320,90),self.row(separator,1021,320,20),self.row('Funding',1050,320,90),
              self.row('Withdraw',1270,320,110)]
        return rows
    def target(self,step,rows=None,diagnostics=None):
        return self.scope['exchange_step_target'](step,self.fixture() if rows is None else rows,self.bounds,diagnostics)
    def test_field_seek_requires_input_and_error_space_inside_the_owned_viewport(self):
        scroll=mock.Mock()
        self.scope.update(public_rows=mock.Mock(return_value=([],object(),self.bounds)),public_words_position=mock.Mock(side_effect=[(200,980),(200,650)]),scroll_public=scroll)
        self.assertEqual(self.scope['exchange_public_field']('Amount to move'),(200,650))
        scroll.assert_called_once_with(5,2)
        self.scope['public_words_position']=mock.Mock(return_value=(200,650));scroll.reset_mock()
        self.assertEqual(self.scope['exchange_public_field']('Amount to move'),(200,650))
        scroll.assert_not_called()
    def test_field_seek_is_bounded_and_does_not_suppress_private_pixel_guards(self):
        scroll=mock.Mock()
        self.scope.update(public_rows=mock.Mock(return_value=([],object(),self.bounds)),public_words_position=mock.Mock(return_value=None),scroll_public=scroll)
        with self.assertRaisesRegex(RuntimeError,'did not fit'):
            self.scope['exchange_public_field']('Amount to move')
        self.assertEqual(scroll.call_count,8)
        scroll.reset_mock();self.scope['public_rows']=mock.Mock(side_effect=RuntimeError('private pixels refused'))
        with self.assertRaisesRegex(RuntimeError,'private pixels refused'):
            self.scope['exchange_public_field']('Amount to move')
        scroll.assert_not_called()
    def test_all_five_steps_use_owned_labels_without_numbered_circle_ocr(self):
        for step,expected in ((1,(225,331)),(2,(507,331)),(3,(760,331)),(4,(1032,331)),(5,(1325,331))):
            diagnostic={}
            self.assertEqual(self.target(step,diagnostics=diagnostic),expected)
            self.assertEqual(diagnostic['region'],[92,264,1508,418])
            self.assertFalse(diagnostic['digitRequired'])
    def test_focused_automatic_scope_checks_default_navigation_lazy_controls_and_recent_swaps(self):
        rows=self.fixture();targets=mock.Mock(side_effect=lambda step,*_: (step*100,300))
        inventory=mock.Mock();automatic=mock.Mock();navigation=mock.Mock();seek=mock.Mock()
        self.scope.update(stage=mock.Mock(),click=mock.Mock(),scroll_public=mock.Mock(),
                          public_rows=mock.Mock(return_value=(rows,object(),self.bounds)),
                          text=lambda:'Bybit Exchange Deposit to Funding Connect your Bybit account in Settings',
                          wait=lambda predicate:self.assertTrue(predicate()),exchange_step_target=targets,
                          observe_exchange_inventory=inventory,click_exchange_step=navigation,
                          scroll_to_public_words=seek,desktop=SimpleNamespace(secret_window=mock.Mock(return_value=False)),
                          report={},passed=mock.Mock(),exchange_automatic_swap_campaign=automatic)
        self.scope['exchange_automatic_swap_focused_campaign']()
        self.assertEqual([call.args[0] for call in targets.call_args_list],[1,2,3,4,5])
        self.assertEqual(inventory.call_args_list,[mock.call(1),mock.call(5)])
        self.assertEqual(navigation.call_args_list,[mock.call(5,'Withdraw to wallet'),mock.call(3,'Swap on Spot')])
        self.assertEqual(seek.call_args_list,[mock.call('Recent swaps'),mock.call('Connect Bybit to load recent swaps')])
        automatic.assert_called_once_with()
        evidence=self.scope['report']['automaticSwapFocusedManualUI']
        self.assertFalse(evidence['networkCatalogueLoadedByDefault'])
        self.assertEqual(evidence['networkCatalogueLoadSteps'],[1,5])
        self.assertEqual(evidence['legacyFullDraftMatrix'],'NOT_RUN in focused mode')
        self.assertFalse(evidence['credentialsOrPayments'])
    def test_focused_automatic_scope_preserves_private_pixel_guard_before_auto_navigation(self):
        automatic=mock.Mock()
        self.scope.update(stage=mock.Mock(),click=mock.Mock(),scroll_public=mock.Mock(),
                          public_rows=mock.Mock(return_value=(self.fixture(),object(),self.bounds)),
                          wait=lambda predicate:True,observe_exchange_inventory=mock.Mock(),click_exchange_step=mock.Mock(),
                          scroll_to_public_words=mock.Mock(),desktop=SimpleNamespace(secret_window=mock.Mock(return_value=True)),
                          PrivateWindowVisible=RuntimeError,report={},passed=mock.Mock(),exchange_automatic_swap_campaign=automatic)
        with self.assertRaisesRegex(RuntimeError,'requested authority'):
            self.scope['exchange_automatic_swap_focused_campaign']()
        automatic.assert_not_called()
    def test_disconnected_automatic_result_check_allows_execute_in_intro_prose(self):
        rows=[];xx=140
        for word in 'Review the full flow before Execute.'.split():
            rows.append(self.row(word,xx,650,len(word)*9));xx+=len(word)*9+8
        self.assertFalse(self.scope['automatic_swap_unexpected_result'](rows,self.bounds))
        self.assertTrue(self.scope['automatic_swap_unexpected_result']([self.row('Execute',140,650,80)],self.bounds))
        quote=[self.row('Estimated',140,650,90),self.row('received:',240,650,90),self.row('100',340,650,40),self.row('USDT',390,650,50)]
        self.assertTrue(self.scope['automatic_swap_unexpected_result'](quote,self.bounds))
        self.assertFalse(self.scope['automatic_swap_unexpected_result']([self.row('Execute',2,650,80)],self.bounds))
        self.assertFalse(self.scope['automatic_swap_unexpected_result']([self.row('Execute',140,1080,80)],self.bounds))
        with self.assertRaisesRegex(RuntimeError,'owned public display'):
            self.scope['automatic_swap_unexpected_result'](rows,(-10,32,1440,1036))
    def automatic_market_campaign_scope(self, private_during_search=False):
        state={'screen':'automatic','typed':''}
        desktop=SimpleNamespace(click=mock.Mock(),park_pointer=mock.Mock(),wait=mock.Mock(return_value=(7,'CryptoWallet')),
                                assert_dialog_owner=mock.Mock(),type=mock.Mock(side_effect=lambda value:state.update(typed=value)))
        def key(value,**_):
            if value=='Escape':state['typed']=''
        desktop.key=mock.Mock(side_effect=key)
        desktop.secret_window=mock.Mock(side_effect=lambda:private_during_search and state['typed']=='BTC')
        def visible():
            if state['screen']=='manual':return 'Bybit Exchange Swap on Spot'
            text='Source wallet / network Asset to send Spot market Buy / Sell Withdrawal network Withdrawal wallet'
            if state['typed']=='BTC':text+=' No markets match your search'
            if state['typed'] in ('NaN','0.0000000000000000001'):text+=" Enter a positive amount within the selected asset's decimal precision"
            return text
        def click(label,**_):
            if label=='Step-by-Step':state['screen']='manual'
        choices=mock.Mock()
        self.scope.update(stage=mock.Mock(),click=mock.Mock(side_effect=click),scroll_public=mock.Mock(),desktop=desktop,
                          exchange_public_field=mock.Mock(return_value=(200,500)),text=visible,wait=lambda predicate:self.assertTrue(predicate()),
                          choose_public_option=choices,scroll_to_public_words=mock.Mock(),public_rows=mock.Mock(return_value=([],object(),self.bounds)),
                          public_label_boxes=lambda label,_: {'Withdrawal network':[(140,650,320,672)],'Withdrawal wallet':[(520,650,700,672)],'Estimate swap':[(140,820,280,842)]}.get(label,[]),
                          automatic_swap_unexpected_result=mock.Mock(return_value=False),exchange_step_target=mock.Mock(return_value=(200,300)),
                          time=SimpleNamespace(sleep=mock.Mock()),PrivateWindowVisible=RuntimeError,report={},passed=mock.Mock())
        return state,desktop,choices
    def test_automatic_campaign_searches_exact_spot_field_and_chooses_both_directions_without_target_dropdown(self):
        _,desktop,choices=self.automatic_market_campaign_scope()
        self.scope['exchange_automatic_swap_campaign']()
        self.assertEqual(choices.call_args_list,[mock.call('Source wallet / network',0),mock.call('Asset to send',0),mock.call('Buy / Sell',0),mock.call('Buy / Sell',1)])
        self.assertIn(mock.call('Spot market'),self.scope['exchange_public_field'].call_args_list)
        desktop.type.assert_has_calls([mock.call('BTC'),mock.call('NaN'),mock.call('0.0000000000000000001'),mock.call('0.1')])
        evidence=self.scope['report']['automaticSwapDisconnectedUI']
        self.assertTrue(evidence['searchableSpotMarket']);self.assertTrue(evidence['emptyUnverifiedCatalogueExplicit'])
        self.assertEqual(set(evidence['withdrawalNetworkAndWalletControls']),{'Withdrawal network','Withdrawal wallet'})
        self.assertFalse(evidence['destinationOrEligibilityFabricated'])
        self.assertEqual(evidence['directionChoices'],['Buy','Sell']);self.assertEqual(evidence['localMarketSearch'],'BTC')
        self.assertTrue(evidence['disconnectedEstimateInert']);self.assertTrue(evidence['amountPrecisionRejected'])
        self.assertEqual(self.scope['exchange_step_target'].call_count,5)
    def test_automatic_market_search_stops_on_private_prompt_without_selecting_a_direction(self):
        _,_,choices=self.automatic_market_campaign_scope(private_during_search=True)
        with self.assertRaisesRegex(RuntimeError,'Searching Automatic Swap markets requested authority'):
            self.scope['exchange_automatic_swap_campaign']()
        self.assertEqual(choices.call_args_list,[mock.call('Source wallet / network',0),mock.call('Asset to send',0)])
        self.assertNotIn('automaticSwapDisconnectedUI',self.scope['report'])
    def test_arrow_digit_or_punctuation_does_not_change_direction(self):
        for separator in ('→','->','>','=','4','?'):
            with self.subTest(separator=separator):
                self.assertEqual(self.target(2,self.fixture(separator)),(507,331))
                self.assertEqual(self.target(4,self.fixture(separator)),(1032,331))
        rows=self.fixture();rows=[r for r in rows if r[11]!='→']
        self.assertEqual(self.target(4,rows),(1032,331))
        rows=[r for r in rows if not (int(r[6]) in (925,1050) and int(r[7])==320)]+[self.row('4Unified→Funding',925,320,215)]
        self.assertEqual(self.target(4,rows),(1032,331))
    def test_reversed_or_foreign_words_cannot_select_the_other_direction(self):
        for mode in ('reversed','foreign','wrapped','distant'):
            rows=[r for r in self.fixture() if not (int(r[6]) in (925,1021,1050) and int(r[7])==320)]
            if mode=='reversed':rows += [self.row('Funding',925,320,90),self.row('Unified',1050,320,90)]
            if mode=='foreign':rows += [self.row('Unified',925,320,90),self.row('Trade',1018,320,27),self.row('Funding',1050,320,90)]
            if mode=='wrapped':rows += [self.row('Unified',925,320,90),self.row('Funding',1050,355,90)]
            if mode=='distant':rows += [self.row('Unified',925,320,90),self.row('Funding',1350,320,90)]
            # A correct economic heading below the guidance is never navigation.
            rows += [self.row('Move',140,500,60),self.row('Unified',210,500,90),self.row('Funding',335,500,90)]
            with self.subTest(mode=mode),self.assertRaisesRegex(RuntimeError,'direction was not uniquely'):
                self.target(4,rows)
    def test_duplicate_step_labels_are_ambiguous_but_economic_controls_outside_band_are_ignored(self):
        rows=self.fixture()+[self.row('Swap',180,500),self.row('Unified',210,540,90),self.row('Funding',335,540,90)]
        self.assertEqual(self.target(3,rows),(760,331))
        self.assertEqual(self.target(4,rows),(1032,331))
        for extra in ([self.row('Unified',925,365,90),self.row('Funding',1050,365,90)],[self.row('Swap',725,365,70)]):
            with self.subTest(step=4 if len(extra)==2 else 3),self.assertRaisesRegex(RuntimeError,'direction was not uniquely'):
                self.target(4 if len(extra)==2 else 3,rows+extra)
    def test_anchors_must_be_unique_complete_ordered_and_inside_owned_geometry(self):
        rows=self.fixture()
        for bad in ([r for r in rows if r[11]!='Bybit'],[r for r in rows if r[11]!='Settings'],
                    rows+[self.row('Bybit',140,200,65),self.row('Exchange',218,200,120)],
                    rows+[self.row(r[11],int(r[6]),465,int(r[8])) for r in rows if int(r[7])==420]):
            with self.subTest(rows=len(bad)),self.assertRaisesRegex(RuntimeError,'anchors were not uniquely'):
                self.target(4,bad)
        for index,value in ((7,'200'),(6,'10')):
            bad=[list(r) for r in rows]
            for row in bad:
                if int(row[7])==420:row[index]=value
            with self.subTest(index=index),self.assertRaisesRegex(RuntimeError,'anchors|band'):
                self.target(4,bad)
        for step in (0,6,True,'4'):
            with self.subTest(step=step),self.assertRaisesRegex(RuntimeError,'Unknown Exchange'):
                self.target(step)
        with self.assertRaisesRegex(RuntimeError,'owned public display'):
            self.scope['exchange_step_target'](4,rows,(80,32,1600,1100))
    def test_stepper_can_wrap_as_whole_buttons_without_deposit_source_fields(self):
        rows=[list(r) for r in self.fixture()]
        for row in rows:
            if int(row[6])>=925 and int(row[7])==320:row[7]='365'
        self.assertEqual(self.target(4,rows),(1032,376))
    def test_click_rechecks_owned_geometry_and_private_guard_before_input(self):
        clicks=mock.Mock();desktop=SimpleNamespace(wait=mock.Mock(return_value=(7,'CryptoWallet')),secret_window=mock.Mock(return_value=False),geometry=mock.Mock(return_value=self.bounds),focus=mock.Mock(),click=clicks,park_pointer=mock.Mock())
        self.scope.update(public_rows=mock.Mock(return_value=(self.fixture(),object(),self.bounds)),desktop=desktop,time=SimpleNamespace(sleep=mock.Mock()),text=mock.Mock(return_value='4. Move Unified to Funding'),wait=lambda condition: self.assertTrue(condition()),PrivateWindowVisible=RuntimeError,report={})
        self.scope['click_exchange_step'](4,'Move Unified to Funding')
        clicks.assert_called_once_with(1032,331)
        self.assertEqual(self.scope['report']['exchangeStepNavigation'][0]['step'],4)
        clicks.reset_mock();desktop.geometry.return_value=(81,32,1440,1036)
        with self.assertRaisesRegex(RuntimeError,'moved before'):self.scope['click_exchange_step'](4,'Move Unified to Funding')
        clicks.assert_not_called();desktop.geometry.return_value=self.bounds;desktop.secret_window.return_value=True
        with self.assertRaisesRegex(RuntimeError,'Private dialog'):self.scope['click_exchange_step'](4,'Move Unified to Funding')
        clicks.assert_not_called()
    def inventory_fixture(self,y=700):
        return [self.row('Asset',140,y,65),self.row('Funding',300,y,90),self.row('balance',400,y,80),
                self.row('Unified',560,y,90),self.row('balance',660,y,80),self.row('Network',820,y,100),
                self.row('Deposit',1050,y,90),self.row('Withdrawal',1250,y,130)]
    def test_inventory_requires_all_six_complete_ordered_same_baseline_columns(self):
        rows=self.inventory_fixture()
        headers=self.scope['exchange_inventory_headers'](rows,self.bounds)
        self.assertEqual(len(headers),6)
        self.assertEqual(headers[1],(300,700,480,722))
        self.assertEqual(headers[-1],(1250,700,1380,722))
        for bad in ([r for r in rows if r[11]!='Withdrawal'],
                    rows+[self.row('Deposit',1170,700,75)],
                    rows+self.inventory_fixture(760),
                    [self.row(r[11],int(r[6]),740 if r[11]=='Network' else int(r[7]),int(r[8])) for r in rows],
                    [self.row('available' if r[11]=='balance' else r[11],int(r[6]),int(r[7]),int(r[8])) for r in rows],
                    [self.row(r[11],1500 if r[11]=='Withdrawal' else int(r[6]),int(r[7]),int(r[8])) for r in rows]):
            with self.subTest(rows=bad):self.assertIsNone(self.scope['exchange_inventory_headers'](bad,self.bounds))
        with self.assertRaisesRegex(RuntimeError,'owned public display'):
            self.scope['exchange_inventory_headers'](rows,(80,32,1600,1100))
    def test_inventory_ignores_other_action_and_navigation_labels_off_its_baseline(self):
        rows=self.fixture()+self.inventory_fixture()+[self.row('Asset',140,550),self.row('Deposit',1050,900)]
        self.assertEqual(len(self.scope['exchange_inventory_headers'](rows,self.bounds)),6)
    def observation_scope(self,frames):
        desktop=SimpleNamespace(wait=mock.Mock(return_value=(7,'CryptoWallet')),secret_window=mock.Mock(return_value=False),geometry=mock.Mock(return_value=self.bounds))
        self.scope.update(public_rows=mock.Mock(side_effect=frames),scroll_public=mock.Mock(),desktop=desktop,PrivateWindowVisible=RuntimeError,report={},exchange_public_frame_contrast_rows=mock.Mock(return_value=[]))
        return desktop
    def disconnected_inventory_frame(self,network=False,unified=False,funding=False):
        complete=self.inventory_fixture(650)
        compact=[complete[0],*complete[3:5]] if unified else complete[:3] if funding else complete[:5]
        caption=[];xx=140
        for word in ('Bybit Unified balances' if unified else 'Bybit Funding balances' if funding else 'Bybit Funding and Unified balances').split():
            width=len(word)*9;caption.append(self.row(word,xx,620,width));xx+=width+8
        filter_rows,picture,_=self.filter_fixture()
        for row in filter_rows:row[7]='500'
        picture=Image.new('RGB',(1600,1100),'white');ImageDraw.Draw(picture).rounded_rectangle((145,503,160,518),radius=2,outline=(118,118,118),fill='white')
        refresh=[self.row('Refresh',152,560,80),self.row('balances',242,560,95)]
        load=[];xx=140
        for word in 'Load Bybit assets and networks'.split():
            width=len(word)*9;load.append(self.row(word,xx,925,width));xx+=width+8
        return self.fixture()+filter_rows+refresh+caption+compact+load+(self.inventory_fixture(850) if network else []),picture,self.bounds
    def test_inventory_observation_scrolls_and_records_only_static_disconnected_evidence(self):
        self.observation_scope([(self.fixture(),object(),self.bounds),([],object(),self.bounds),self.disconnected_inventory_frame(unified=True)])
        self.scope['observe_exchange_inventory'](3)
        self.assertEqual(self.scope['scroll_public'].call_args_list,[mock.call(4,35),mock.call(5,2)])
        observed=self.scope['report']['exchangeInventoryObservations'][0]
        self.assertEqual(observed['step'],3)
        self.assertTrue(observed['disconnectedStateObservedBeforeScroll'])
        self.assertEqual(len(observed['balanceHeaders']),2)
        self.assertTrue(observed['unifiedOnly'])
        self.assertEqual(observed['balanceCaption'][0],140)
        self.assertEqual(observed['networkHeaders'],[])
        self.assertFalse(observed['authenticatedRowsObserved'])
        self.assertNotIn('Connect',str(observed))
    def test_inventory_observation_requires_disconnected_guidance_and_keeps_bounds_private_guards(self):
        self.observation_scope([(self.fixture(),object(),self.bounds)]+[(self.inventory_fixture()[:3],object(),self.bounds)]*8)
        with self.assertRaisesRegex(RuntimeError,'did not fit'):self.scope['observe_exchange_inventory'](5)
        self.assertNotIn('exchangeInventoryObservations',self.scope['report'])
        for mode in ('private','moved','capture-private'):
            desktop=self.observation_scope([self.disconnected_inventory_frame(),self.disconnected_inventory_frame()])
            if mode=='private':desktop.secret_window.return_value=True
            elif mode=='moved':desktop.geometry.return_value=(81,32,1440,1036)
            else:self.scope['public_rows'].side_effect=RuntimeError('private pixels refused')
            with self.subTest(mode=mode),self.assertRaisesRegex(RuntimeError,'Private dialog|moved|private pixels'):
                self.scope['observe_exchange_inventory'](2)
            self.assertNotIn('exchangeInventoryObservations',self.scope['report'])
    def test_inventory_disconnected_state_requires_one_complete_owned_nearby_phrase(self):
        for mode in ('outside','split','duplicate','remote'):
            rows,picture,bounds=self.disconnected_inventory_frame()
            guidance=[list(row) for row in rows if int(row[7])==420]
            rows=[row for row in rows if int(row[7])!=420]
            if mode=='outside':
                for row in guidance:row[6]=str(int(row[6])-200)
            elif mode=='split':guidance[3][7]='670'
            elif mode=='duplicate':rows += [list(row) for row in guidance]
            else:
                for row in guidance:row[7]='900'
            rows += guidance
            self.observation_scope([(rows,picture,bounds)]*8)
            with self.subTest(mode=mode),self.assertRaisesRegex(RuntimeError,'context missing'):
                self.scope['observe_exchange_inventory'](4)
            self.assertNotIn('exchangeInventoryObservations',self.scope['report'])
    def test_compact_balance_table_cannot_be_the_repeated_network_catalogue(self):
        compact=self.inventory_fixture(650)[:5]
        self.assertEqual(len(self.scope['exchange_balance_headers'](compact,self.bounds)),3)
        self.assertIsNone(self.scope['exchange_balance_headers'](self.inventory_fixture(650),self.bounds))
        for bad in (compact[:-1],compact+[self.row('Asset',235,650,50)],compact+self.inventory_fixture(800)[:5]):
            self.assertIsNone(self.scope['exchange_balance_headers'](bad,self.bounds))
        for step in (1,5):
            frame=self.disconnected_inventory_frame(funding=step==5)
            self.observation_scope([frame]*2)
            self.scope['exchange_public_frame_contrast_rows'].return_value=frame[0]
            self.scope['observe_exchange_inventory'](step)
            observed=self.scope['report']['exchangeInventoryObservations'][0]
            self.assertEqual(observed['networkHeaders'],[])
            self.assertTrue(observed['networkLoadControl'])
            self.assertFalse(observed['networkCatalogueLoadedByDefault'])
        for step in (1,2,3,4,5):
            self.observation_scope([self.disconnected_inventory_frame(True)]*2)
            self.scope['exchange_public_frame_contrast_rows'].return_value=self.disconnected_inventory_frame(True)[0]
            with self.assertRaisesRegex(RuntimeError,'before an explicit request'):self.scope['observe_exchange_inventory'](step)
    def test_default_catalogue_requires_one_visible_owned_load_control(self):
        for step in (1,5):
            for mode in ('missing','duplicate','outside'):
                rows,picture,bounds=self.disconnected_inventory_frame(funding=step==5)
                controls=[list(row) for row in rows if row[7]=='925']
                rows=[row for row in rows if row[7]!='925']
                if mode=='duplicate':rows += controls+[list(row) for row in controls]
                elif mode=='outside':
                    for row in controls:row[7]='1080'
                    rows += controls
                self.observation_scope([(rows,picture,bounds)]*9)
                self.scope['exchange_public_frame_contrast_rows'].return_value=rows
                with self.subTest(step=step,mode=mode),self.assertRaisesRegex(RuntimeError,'did not fit'):
                    self.scope['observe_exchange_inventory'](step)
                self.assertNotIn('exchangeInventoryObservations',self.scope['report'])
    def test_unified_only_balance_headers_require_exact_columns_without_funding_or_network_headers(self):
        rows,_,_=self.disconnected_inventory_frame(unified=True)
        headers=self.scope['exchange_balance_headers'](rows,self.bounds,unified_only=True)
        self.assertEqual(len(headers),2)
        self.assertEqual(headers[1],(560,650,740,672))
        self.assertIsNone(self.scope['exchange_balance_headers'](rows,self.bounds))
        for bad in (rows+[self.row('Funding',300,650,90),self.row('balance',400,650,80)],
                    rows+[self.row('Network',820,650,100)],
                    rows+[self.row('Asset',235,650,50)],
                    [row for row in rows if not(row[11]=='balance' and row[7]=='650')]):
            with self.subTest(rows=bad):self.assertIsNone(self.scope['exchange_balance_headers'](bad,self.bounds,unified_only=True))
    def test_balance_caption_is_exact_unique_owned_and_bound_above_its_table(self):
        for unified,funding in ((False,False),(True,False),(False,True)):
            rows,_,_=self.disconnected_inventory_frame(unified=unified,funding=funding)
            headers=self.scope['exchange_balance_headers'](rows,self.bounds,unified_only=unified,funding_only=funding)
            caption=self.scope['exchange_balance_caption'](rows,self.bounds,headers,unified_only=unified,funding_only=funding)
            self.assertEqual(caption[0],140);self.assertEqual(caption[1],620)
            for mode in ('missing','duplicate','below','remote','foreign'):
                bad=[]
                for row in rows:
                    if row[7]!='620':bad.append(row);continue
                    if mode=='missing':continue
                    changed=list(row)
                    if mode=='below':changed[7]='700'
                    elif mode=='remote':changed[7]='500'
                    elif mode=='foreign':changed[6]=str(int(changed[6])+200)
                    bad.append(changed)
                    if mode=='duplicate':bad.append(list(changed))
                with self.subTest(unified=unified,funding=funding,mode=mode):self.assertIsNone(self.scope['exchange_balance_caption'](bad,self.bounds,headers,unified_only=unified,funding_only=funding))
    def test_funding_only_withdrawal_headers_reject_unified_or_catalogue_columns(self):
        rows,_,_=self.disconnected_inventory_frame(network=True,funding=True)
        headers=self.scope['exchange_balance_headers'](rows,self.bounds,funding_only=True)
        self.assertEqual(len(headers),2)
        self.assertEqual(headers[1],(300,650,480,672))
        self.assertIsNone(self.scope['exchange_balance_headers'](rows,self.bounds))
        self.assertIsNone(self.scope['exchange_balance_headers'](rows,self.bounds,unified_only=True))
        for bad in (rows+[self.row('Unified',560,650,90),self.row('balance',660,650,80)],
                    rows+[self.row('Network',820,650,100)],
                    rows+[self.row('Asset',235,650,50)],
                    [row for row in rows if not(row[11]=='balance' and row[7]=='650')]):
            with self.subTest(rows=bad):self.assertIsNone(self.scope['exchange_balance_headers'](bad,self.bounds,funding_only=True))
        frame=self.disconnected_inventory_frame(funding=True)
        self.observation_scope([frame]*2)
        self.scope['exchange_public_frame_contrast_rows'].return_value=frame[0]
        self.scope['observe_exchange_inventory'](5)
        observed=self.scope['report']['exchangeInventoryObservations'][0]
        self.assertTrue(observed['fundingOnly']);self.assertFalse(observed['unifiedOnly'])
        self.assertEqual(len(observed['balanceHeaders']),2);self.assertEqual(observed['networkHeaders'],[])
        self.assertTrue(observed['networkLoadControl']);self.assertFalse(observed['networkCatalogueLoadedByDefault'])
        self.assertIsNone(self.scope['exchange_balance_headers'](rows,self.bounds,unified_only=True,funding_only=True))
    def test_withdrawal_load_control_uses_contrast_from_the_same_owned_frame(self):
        rows,picture,bounds=self.disconnected_inventory_frame(funding=True)
        plain=[row for row in rows if row[7]!='925']
        self.observation_scope([(plain,picture,bounds)]*2)
        self.scope['exchange_public_frame_contrast_rows'].return_value=rows
        self.scope['observe_exchange_inventory'](5)
        observed=self.scope['report']['exchangeInventoryObservations'][0]
        self.assertTrue(observed['contrastPass']);self.assertTrue(observed['fundingOnly'])
        self.assertEqual(len(observed['balanceHeaders']),2)
        self.assertEqual(observed['networkLoadControl'][1],925)
        frames=self.scope['report']['exchangeWithdrawalInventoryFrames']
        self.assertEqual(len(frames),1)
        self.assertEqual(frames[0]['ordinary']['labels']['Load Bybit assets and networks'],[])
        self.assertEqual(len(frames[0]['contrast']['labels']['Load Bybit assets and networks']),1)
        self.assertTrue(frames[0]['contrast']['compactHeadersMatched'])
        self.assertTrue(frames[0]['contrast']['captionMatched'])
        self.scope['exchange_public_frame_contrast_rows'].assert_called_once_with(picture)
    def test_withdrawal_contrast_cannot_borrow_headers_from_the_ordinary_frame(self):
        rows,picture,bounds=self.disconnected_inventory_frame(funding=True)
        load_only=[row for row in rows if row[7] not in ('620','650')]
        self.observation_scope([(rows,picture,bounds)]*9)
        self.scope['exchange_public_frame_contrast_rows'].return_value=load_only
        with self.assertRaisesRegex(RuntimeError,'did not fit'):self.scope['observe_exchange_inventory'](5)
        self.assertNotIn('exchangeInventoryObservations',self.scope['report'])
        self.assertEqual(len(self.scope['report']['exchangeWithdrawalInventoryFrames']),8)
    def test_deposit_refresh_is_unique_owned_and_bound_above_its_balance_caption(self):
        rows,_,_=self.disconnected_inventory_frame(network=True)
        headers=self.scope['exchange_balance_headers'](rows,self.bounds)
        caption=self.scope['exchange_balance_caption'](rows,self.bounds,headers)
        self.assertEqual(self.scope['exchange_balance_refresh_above'](rows,self.bounds,caption,headers),(152,560,337,582))
        centered=[row for row in rows if row[7]!='560']+[self.row('Refresh',450,560,80),self.row('balances',540,560,95)]
        self.assertEqual(self.scope['exchange_balance_refresh_above'](centered,self.bounds,caption,headers),(450,560,635,582))
        for mode in ('missing','duplicate','below','remote','foreign','outside'):
            bad=[]
            for row in rows:
                if row[7]!='560':bad.append(row);continue
                if mode=='missing':continue
                changed=list(row)
                if mode=='below':changed[7]='700'
                elif mode=='remote':changed[7]='250'
                elif mode=='foreign':changed[6]=str(int(changed[6])+700)
                elif mode=='outside':changed[6]=str(int(changed[6])-200)
                bad.append(changed)
            if mode=='duplicate':bad.extend(list(row) for row in rows if row[7]=='560')
            with self.subTest(mode=mode):self.assertIsNone(self.scope['exchange_balance_refresh_above'](bad,self.bounds,caption,headers))
        self.assertIsNone(self.scope['exchange_balance_refresh_above'](rows,self.bounds,None,headers))
        self.assertIsNone(self.scope['exchange_balance_refresh_above'](rows,self.bounds,caption,headers[:2]))
    def test_deposit_inventory_observation_requires_and_records_refresh_above_balances(self):
        frame=self.disconnected_inventory_frame()
        self.observation_scope([frame]*2)
        self.scope['exchange_public_frame_contrast_rows'].return_value=frame[0]
        self.scope['observe_exchange_inventory'](1)
        observed=self.scope['report']['exchangeInventoryObservations'][0]
        self.assertEqual(observed['refreshAboveBalances'],[152,560,337,582])
        self.assertFalse(observed['selectionInstructions'])
        self.assertEqual(observed['authenticatedRefreshPreservesKnownRows'],'NOT_RUN')
        self.assertEqual(observed['authenticatedRefreshFailureStatus'],'NOT_RUN')
        rows,picture,bounds=self.disconnected_inventory_frame()
        rows=[row for row in rows if row[7]!='560']
        self.observation_scope([(rows,picture,bounds)]*9)
        self.scope['exchange_public_frame_contrast_rows'].return_value=rows
        with self.assertRaisesRegex(RuntimeError,'did not fit'):self.scope['observe_exchange_inventory'](1)
        self.assertNotIn('exchangeInventoryObservations',self.scope['report'])
    def test_deposit_diagnostic_retains_only_whitelisted_owned_public_label_geometry(self):
        rows,_,_=self.disconnected_inventory_frame(network=True)
        rows += [self.row('PRIVATE_DIAGNOSTIC_CANARY',300,300,300),self.row('Refresh',2,100,80),self.row('balances',92,100,95)]
        evidence=self.scope['exchange_deposit_inventory_evidence'](rows,self.bounds)
        self.assertEqual(evidence['labels']['Refresh balances'],[[152,560,337,582]])
        self.assertTrue(evidence['compactHeadersMatched']);self.assertTrue(evidence['captionMatched'])
        self.assertTrue(evidence['refreshAboveMatched']);self.assertTrue(evidence['networkHeadersMatched'])
        self.assertNotIn('PRIVATE_DIAGNOSTIC_CANARY',json.dumps(evidence))
        self.assertNotIn('Connect',json.dumps(evidence));self.assertNotIn('Settings',json.dumps(evidence))
        with self.assertRaisesRegex(RuntimeError,'owned public display'):
            self.scope['exchange_deposit_inventory_evidence'](rows,(-10,32,1440,1036))
    def test_contrast_diagnostic_decodes_the_same_immutable_public_frame_in_memory(self):
        row=self.row('Refresh',304,1120,160);row[9]='44'
        decoder=mock.Mock(return_value=('header\n'+'\t'.join(row)+'\n').encode())
        self.scope['subprocess']=SimpleNamespace(check_output=decoder,DEVNULL=subprocess.DEVNULL)
        picture=Image.new('RGB',(1600,1100),(235,235,235))
        rows=self.scope['exchange_public_frame_contrast_rows'](picture)
        self.assertEqual(rows[0][6:10],['152','560','80','22'])
        self.assertEqual(picture.getpixel((0,0)),(235,235,235))
        self.assertEqual(decoder.call_args.args[0],['tesseract','stdin','stdout','--psm','11','tsv'])
        converted=Image.open(io.BytesIO(decoder.call_args.kwargs['input']))
        self.assertEqual(converted.size,(3200,2200));self.assertEqual(converted.getpixel((0,0)),255)
    def test_contrast_acceptance_measures_the_disabled_label_and_headers_from_the_same_public_frame(self):
        rows,picture,bounds=self.disconnected_inventory_frame()
        plain=[row for row in rows if row[7]!='560']
        self.observation_scope([(plain,picture,bounds)]*9)
        self.scope['exchange_public_frame_contrast_rows'].return_value=rows
        self.scope['observe_exchange_inventory'](1)
        frames=self.scope['report']['exchangeDepositInventoryFrames']
        self.assertEqual(len(frames),1)
        for index,frame in enumerate(frames):
            self.assertEqual(frame['frame'],index+1);self.assertEqual(frame['window'],list(bounds))
            self.assertEqual(frame['ordinary']['labels']['Refresh balances'],[])
            self.assertFalse(frame['ordinary']['refreshAboveMatched'])
            self.assertEqual(frame['contrast']['labels']['Refresh balances'],[[152,560,337,582]])
            self.assertTrue(frame['contrast']['refreshAboveMatched'])
        observed=self.scope['report']['exchangeInventoryObservations'][0]
        self.assertTrue(observed['contrastPass'])
        self.assertEqual(observed['refreshAboveBalances'],[152,560,337,582])
        self.assertEqual(self.scope['exchange_public_frame_contrast_rows'].call_args_list,[mock.call(picture)])
    def test_contrast_acceptance_does_not_borrow_headers_from_an_ordinary_or_earlier_frame(self):
        rows,picture,bounds=self.disconnected_inventory_frame()
        other_picture=picture.copy()
        refresh_only=self.fixture()+[row for row in rows if row[7]=='560']
        headers_only=[row for row in rows if row[7]!='560']
        self.observation_scope([(rows,picture,bounds),(rows,picture,bounds)]+[(rows,other_picture,bounds)]*7)
        self.scope['exchange_public_frame_contrast_rows'].side_effect=lambda image:refresh_only if image is picture else headers_only
        with self.assertRaisesRegex(RuntimeError,'did not fit'):self.scope['observe_exchange_inventory'](1)
        frames=self.scope['report']['exchangeDepositInventoryFrames']
        self.assertEqual(len(frames),8)
        self.assertTrue(frames[0]['ordinary']['refreshAboveMatched'])
        self.assertTrue(frames[0]['contrast']['labels']['Refresh balances'])
        self.assertFalse(frames[0]['contrast']['compactHeadersMatched'])
        for frame in frames[1:]:
            self.assertTrue(frame['contrast']['compactHeadersMatched'])
            self.assertEqual(frame['contrast']['labels']['Refresh balances'],[])
            self.assertFalse(frame['contrast']['refreshAboveMatched'])
        self.assertNotIn('exchangeInventoryObservations',self.scope['report'])
    def test_removed_selection_instructions_are_rejected_only_in_the_owned_public_viewport(self):
        instructions=('Select an asset with a positive Funding balance.','Select an asset in the balances table.','Select an asset with a positive Unified balance.')
        for instruction in instructions:
            words=[];xx=140
            for word in instruction.split():
                width=len(word)*9;words.append(self.row(word,xx,580,width));xx+=width+8
            with self.subTest(instruction=instruction),self.assertRaisesRegex(RuntimeError,'Removed Exchange asset-selection instruction'):
                self.scope['exchange_selection_instructions_absent'](self.fixture()+words,self.bounds)
            for row in words:row[7]='80'
            self.scope['exchange_selection_instructions_absent'](self.fixture()+words,self.bounds)
        self.scope['exchange_selection_instructions_absent'](self.fixture(),self.bounds)
        with self.assertRaisesRegex(RuntimeError,'owned public display'):
            self.scope['exchange_selection_instructions_absent']([],(-10,32,1440,1036))
    def test_disconnected_withdrawal_needs_no_instruction_dropdown_or_fabricated_selection(self):
        rows=self.fixture()
        state=self.scope['exchange_unselected_withdrawal'](rows,self.bounds)
        self.assertFalse(state['assetDropdown']);self.assertFalse(state['selectedOrWithdrawn'])
        self.assertFalse(state['selectionInstructions'])
        self.assertEqual(state['authenticatedWithdrawalRowSelection'],'NOT_RUN')
        for mode in ('missing-context','dropdown','selected','instruction'):
            bad=[list(row) for row in rows]
            if mode=='missing-context':bad=[row for row in bad if row[7]!='420']
            else:
                xx=140
                label='Asset to withdraw' if mode=='dropdown' else 'Selected asset: USDT' if mode=='selected' else 'Select an asset in the balances table.'
                for word in label.split():
                    width=len(word)*9;bad.append(self.row(word,xx,720,width));xx+=width+8
            with self.subTest(mode=mode),self.assertRaises(RuntimeError):self.scope['exchange_unselected_withdrawal'](bad,self.bounds)
    def test_deposit_blur_rechecks_exact_owned_heading_private_state_and_process(self):
        heading=[self.row('Deposit',140,580,75),self.row('to',225,580,25),self.row('Funding',260,580,90)]
        for mode in ('success','private','moved','owner','missing','duplicate'):
            rows=[] if mode=='missing' else heading+heading if mode=='duplicate' else heading
            desktop=self.observation_scope([(rows,object(),self.bounds)])
            desktop.assert_dialog_owner=mock.Mock();desktop.focus=mock.Mock();desktop.click=mock.Mock();desktop.park_pointer=mock.Mock()
            self.scope.update(time=SimpleNamespace(sleep=mock.Mock()))
            if mode=='private':desktop.secret_window.return_value=True
            elif mode=='moved':desktop.geometry.return_value=(81,32,1440,1036)
            elif mode=='owner':desktop.assert_dialog_owner.side_effect=RuntimeError('foreign owner')
            if mode=='success':
                self.scope['blur_exchange_deposit_amount']()
                desktop.assert_dialog_owner.assert_called_once_with(7);desktop.click.assert_called_once_with(245,591)
            else:
                with self.subTest(mode=mode),self.assertRaises(RuntimeError):self.scope['blur_exchange_deposit_amount']()
                desktop.click.assert_not_called()
    def control_palette(self):
        colors={'surface':(255,255,255),'input':(255,255,255),'border':(197,207,219),'primary':(32,99,67),'error':(139,37,48),'disabled':(245,247,250)}
        self.scope['palette']=lambda:colors
        return colors
    def filter_fixture(self,checked=False):
        colors=self.control_palette()
        rows=[self.row('Show',174,650,45),self.row('zero',229,650,40),self.row('balances',279,650,85)]
        picture=Image.new('RGB',(1600,1100),colors['surface']);draw=ImageDraw.Draw(picture)
        draw.rounded_rectangle((145,653,160,668),radius=2,outline=(118,118,118),fill=colors['primary'] if checked else colors['surface'])
        if checked:draw.line((148,660,151,664,158,656),fill='white',width=2)
        return rows,picture,self.bounds
    def test_zero_filter_measures_exact_checkbox_default_off_and_explicit_on(self):
        for checked in (False,True):
            rows,picture,bounds=self.filter_fixture(checked)
            state=self.scope['exchange_zero_filter_state'](rows,picture,bounds)
            self.assertEqual(state,{'box':[145,653,161,669],'checked':checked})
        rows,picture,bounds=self.filter_fixture()
        for bad in (rows[:-1],rows+rows,[self.row(r[11],int(r[6])-160,int(r[7]),int(r[8])) for r in rows]):
            with self.assertRaisesRegex(RuntimeError,'uniquely visible'):self.scope['exchange_zero_filter_state'](bad,picture,bounds)
        ImageDraw.Draw(picture).rectangle((145,653,160,668),fill='white')
        with self.assertRaisesRegex(RuntimeError,'uniquely measured'):self.scope['exchange_zero_filter_state'](rows,picture,bounds)
    def test_zero_filter_toggle_rechecks_private_owner_geometry_and_returns_off(self):
        off,on=self.filter_fixture(False),self.filter_fixture(True)
        for mode in ('success','default-on','private','moved','unchanged','foreign-owner'):
            desktop=self.observation_scope([on if mode=='default-on' else off,on,off])
            desktop.assert_dialog_owner=mock.Mock();desktop.focus=mock.Mock();desktop.click=mock.Mock();desktop.park_pointer=mock.Mock()
            self.scope.update(time=SimpleNamespace(sleep=mock.Mock()))
            if mode=='private':desktop.secret_window.return_value=True
            elif mode=='moved':desktop.geometry.return_value=(81,32,1440,1036)
            elif mode=='unchanged':self.scope['public_rows'].side_effect=[off,off]
            elif mode=='foreign-owner':desktop.assert_dialog_owner.side_effect=RuntimeError('foreign owner')
            if mode=='success':
                self.scope['observe_exchange_zero_filter_toggle']()
                self.assertEqual(desktop.click.call_count,2)
                self.assertFalse(self.scope['report']['exchangeZeroBalanceFilter']['defaultChecked'])
                self.assertTrue(self.scope['report']['exchangeZeroBalanceFilter']['toggleOnAndOff'])
            else:
                with self.subTest(mode=mode),self.assertRaises(RuntimeError):self.scope['observe_exchange_zero_filter_toggle']()
                if mode!='unchanged':desktop.click.assert_not_called()
    def transfer_fixture(self,step=2):
        colors=self.control_palette()
        label='Deposit amount (ETH)' if step==1 else 'Amount to move'
        action='Deposit' if step==1 else 'Move to Unified' if step==2 else 'Move to Funding'
        rows=[]
        for phrase,xx,yy in ((label,140,680),(action,604,725)):
            for word in phrase.split():
                width=len(word)*9;rows.append(self.row(word,xx,yy,width));xx+=width+8
        picture=Image.new('RGB',(1600,1100),colors['surface']);draw=ImageDraw.Draw(picture)
        draw.rounded_rectangle((140,713,580,757),radius=6,fill=colors['input'],outline=colors['border'])
        faded=tuple(round(.45*a+.55*b) for a,b in zip(colors['border'],colors['surface']))
        draw.rounded_rectangle((590,713,755 if step!=1 else 685,757),radius=6,fill=colors['disabled'],outline=faded)
        return rows,picture,self.bounds
    def test_compact_transfer_and_deposit_actions_require_same_row_complete_independent_controls(self):
        for step in (1,2,4):
            rows,picture,bounds=self.transfer_fixture(step)
            measured=self.scope['exchange_transfer_geometry'](step,rows,picture,bounds)
            self.assertEqual(measured['input'],[140,713,580,757]);self.assertTrue(measured['sameRow'])
            self.assertEqual(measured['button'][0],590)
        rows,picture,bounds=self.transfer_fixture(1)
        rows.extend([self.row('Deposit',709,725,63),self.row('max',780,725,27)])
        with self.assertRaisesRegex(RuntimeError,'Removed Deposit Max'):
            self.scope['exchange_transfer_geometry'](1,rows,picture,bounds)
        rows,picture,bounds=self.transfer_fixture()
        for mode in ('missing','duplicate','below','broken','enabled'):
            bad=[list(row) for row in rows];frame=picture.copy()
            if mode=='missing':bad=[row for row in bad if int(row[7])!=725]
            elif mode=='duplicate':bad+=rows[-3:]
            elif mode=='below':
                for row in bad:
                    if int(row[7])==725:row[7]='800'
            elif mode=='broken':ImageDraw.Draw(frame).line((150,713,570,713),fill='white')
            else:ImageDraw.Draw(frame).rectangle((596,719,749,751),fill=(233,238,245))
            with self.subTest(mode=mode),self.assertRaises(RuntimeError):self.scope['exchange_transfer_geometry'](2,bad,frame,bounds)
    def test_unverified_move_measures_compact_row_and_rechecks_owner_before_click(self):
        for mode in ('success','private','moved'):
            desktop=self.observation_scope([self.transfer_fixture()])
            desktop.assert_dialog_owner=mock.Mock();desktop.focus=mock.Mock();desktop.click=mock.Mock();desktop.park_pointer=mock.Mock()
            self.scope.update(exchange_public_field=mock.Mock(),time=SimpleNamespace(sleep=mock.Mock()))
            if mode=='private':desktop.secret_window.return_value=True
            if mode=='moved':desktop.geometry.return_value=(81,32,1440,1036)
            if mode=='success':
                self.scope['click_unverified_exchange_move'](2)
                self.scope['exchange_public_field'].assert_called_once_with('Amount to move')
                self.scope['public_rows'].assert_called_once_with(contrast=True,with_picture=True,with_geometry=True)
                desktop.assert_dialog_owner.assert_called_once_with(7);desktop.click.assert_called_once()
            else:
                with self.assertRaisesRegex(RuntimeError,'Private dialog|moved'):self.scope['click_unverified_exchange_move'](2)
                desktop.click.assert_not_called()
    def test_public_control_failure_capture_checks_owner_before_and_after_atomic_publication(self):
        target=(140,510,178,548)
        for mode in ('success','capture-private','moved-before','owner-before','private-after','owner-after'):
            with tempfile.TemporaryDirectory(prefix='owned-public-control-test-') as folder:
                picture=Image.new('RGB',(1600,1100),'white')
                desktop=self.observation_scope([([],picture,self.bounds)])
                owner=mock.Mock();desktop.assert_dialog_owner=owner
                verify=mock.Mock(return_value=7)
                self.scope.update(REPORTS=pathlib.Path(folder),args=SimpleNamespace(report_name='public-control-test'),tempfile=tempfile,pathlib=pathlib,verify_public_tab_frame=verify)
                if mode=='capture-private':self.scope['public_rows'].side_effect=RuntimeError('private pixels refused')
                elif mode=='moved-before':self.scope['public_rows'].return_value=([],picture,(81,32,1440,1036));self.scope['public_rows'].side_effect=None
                elif mode=='owner-before':owner.side_effect=RuntimeError('foreign owner')
                elif mode=='private-after':verify.side_effect=[7,RuntimeError('private dialog appeared')]
                elif mode=='owner-after':owner.side_effect=[{},RuntimeError('foreign owner')]
                if mode=='success':
                    self.scope['retain_exchange_control_failure'](self.bounds,target,'move-control')
                    self.assertEqual(owner.call_count,2)
                    self.assertEqual(len(list(pathlib.Path(folder).glob('*.png'))),1)
                    self.assertEqual(self.scope['report']['exchangeMoveFailure']['publicCrop'],[92,440,1508,878])
                else:
                    with self.subTest(mode=mode),self.assertRaises(RuntimeError):self.scope['retain_exchange_control_failure'](self.bounds,target,'move-control')
                    self.assertEqual(list(pathlib.Path(folder).iterdir()),[])
    def root_return_fixture(self):
        rows=[]
        for label,y in (('Add deterministic account',330),('Recover deterministic accounts',420),('Recover deterministic accounts',520)):
            left=140
            for word in label.split():
                width=len(word)*9;rows.append(self.row(word,left,y,width));left+=width+10
        return rows
    def overview_return_fixture(self):
        headers=wallet_header_fixture(300,140)
        names=('Ethereum','NEAR','HyperEVM','HyperCore','Aptos','Base','Arbitrum','TON','Bitcoin')
        return headers+[self.row(name,145,380+index*50,75) for index,name in enumerate(names)]
    def test_exchange_return_needs_visible_root_actions_and_all_nine_owned_network_rows(self):
        observe=self.scope['exchange_return_visibility']
        root=self.root_return_fixture();overview=self.overview_return_fixture()
        self.assertIn('recover',observe('root',root,self.bounds))
        self.assertEqual(observe('overview',overview,self.bounds)['visibleNetworks'],9)
        self.assertIsNone(observe('root',root[:6],self.bounds))
        self.assertIsNone(observe('overview',wallet_header_fixture(300,140),self.bounds))
        missing=[row for row in overview if row[11]!='NEAR']+[self.row('NEAR',650,430,75)]
        self.assertIsNone(observe('overview',missing,self.bounds))
        for rows in ([self.row(r[11],int(r[6]),int(r[7])+700,int(r[8])) for r in root],overview+[self.row('NEAR',145,900,75)]):
            self.assertIsNone(observe('root' if rows[0][11]=='Add' else 'overview',rows,self.bounds))
    def test_exchange_return_observation_rechecks_private_and_window_geometry(self):
        rows=self.root_return_fixture()
        desktop=self.observation_scope([(rows,object(),self.bounds)])
        self.scope['wait']=lambda condition:condition()
        self.assertIn('add',self.scope['observe_exchange_return']('root'))
        for mode in ('private','moved'):
            desktop=self.observation_scope([(rows,object(),self.bounds)])
            if mode=='private':desktop.secret_window.return_value=True
            else:desktop.geometry.return_value=(81,32,1440,1036)
            with self.subTest(mode=mode),self.assertRaisesRegex(RuntimeError,'Private dialog|moved'):
                self.scope['observe_exchange_return']('root')
    def test_three_exchange_scroll_roundtrips_never_scroll_after_root_or_group_navigation(self):
        events=[]
        def returned(kind):events.append(('observed',kind));return {'visibleNetworks':9} if kind=='overview' else {'add':[],'recover':[]}
        self.scope.update(stage=mock.Mock(),click=lambda label,**kw:events.append(('click',label)),
                          wait=lambda condition:self.assertTrue(condition()),text=lambda:'Bybit Exchange',
                          observe_exchange_inventory=lambda number:events.append(('inventory',number)),
                          scroll_public=lambda button,count:events.append(('scroll',button,count)),
                          public_rows=lambda:[],observe_exchange_return=returned,report={},passed=mock.Mock())
        self.scope['exchange_scroll_return_campaign']()
        self.assertEqual(len(self.scope['report']['exchangeScrollReturns']),3)
        for index,event in enumerate(events):
            if event==('click','Exchange'):self.assertEqual(events[index+1],('scroll',4,35))
            if event==('click','Main wallet'):self.assertEqual(events[index+1],('observed','root'))
            if event==('click','Account 0'):self.assertEqual(events[index+1],('observed','overview'))
        self.assertEqual(events.count(('scroll',4,35)),3)
        self.assertEqual(events.count(('scroll',5,8)),3)
        events.clear();self.scope['public_rows']=lambda:[self.row('Bybit',140,240,65),self.row('Exchange',218,240,120)]
        with self.assertRaisesRegex(RuntimeError,'not vertically displaced'):self.scope['exchange_scroll_return_campaign']()
        self.assertNotIn(('click','Main wallet'),events)

class WailsAccountLayout(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('account_overview_headers','account_overview_visible','address_phrase_bounds','longest_network_label_bounds','action_row_targets','account_header_observation','table_refresh_target','wallet_child_tab_observation','public_tab_bands','utility_icon_targets','palette','public_icon_rectangles','public_label_boxes','account_add_target','public_tab_point','public_tab_crop_bounds','public_tab_ocr_rows','public_tab_static_rows','verify_public_tab_frame','click_public_tab','show_account_zero_overview','click','overview_layout','wait','tab_menu_targets','recipient_input_geometry','native_tab_menu_shortcut','observe_invalid_recipient_geometry')
        self.scope={'appearance':{'theme':'light','fontSize':18},'re':re,'io':io,'Image':Image,'ImageOps':ImageOps,
                    'subprocess':SimpleNamespace(check_output=mock.Mock(return_value=b'header\n'),DEVNULL=subprocess.DEVNULL)}
        exec(compile(ast.Module(body=[n for n in tree.body if isinstance(n,ast.FunctionDef) and n.name in names],type_ignores=[]),'account-layout-observations','exec'),self.scope)
        self.bounds=(80,32,1440,1036)
    def row(self,text,x,y,width=70):
        return ['5','1','1','1','1','1',str(x),str(y),str(width),'18','99',text]
    def headers(self):
        return [*wallet_header_fixture(300,150)]
    def picture(self,rects):
        colors=self.scope['palette']();picture=Image.new('RGB',(1600,1100),colors['surface'])
        for rect in rects:ImageDraw.Draw(picture).rounded_rectangle(rect,radius=7,fill=colors['button'],outline=colors['border'])
        return picture
    def test_account_overview_needs_unique_ordered_same_baseline_headers_without_group_dropdown(self):
        headers=self.headers()
        self.assertTrue(self.scope['account_overview_visible'](headers))
        for rows in (headers+headers,headers[1:],[self.row('Account',150,300),self.row('group',230,300)],
                     [self.row(r[11],int(r[6]),int(r[7])+(40 if r[11]=='Receive' else 0),int(r[8])) for r in headers]):
            with self.subTest(rows=rows):self.assertFalse(self.scope['account_overview_visible'](rows))
    def test_overview_requires_the_exact_in_usd_heading(self):
        rows=self.headers();self.assertTrue(self.scope['account_overview_visible'](rows))
        next(row for row in rows if row[11]=='In')[11]='USD'
        next(row for row in reversed(rows) if row[11]=='USD')[11]='balance'
        self.assertFalse(self.scope['account_overview_visible'](rows))
    def overview_frame(self,top=350,geometry=None,kind=None):
        names=['Ethereum','Base','HyperEVM','HyperCore','NEAR','Aptos','Arbitrum','TON','Bitcoin']
        if kind=='missing':names=names[:-1]
        if kind=='changed':names[-1]='Decred'
        headers=wallet_header_fixture(300,150)
        for header in headers[1:]:header[6]=str(int(header[6])+200)
        rows=headers+[self.row(name,150,top+index*60,90) for index,name in enumerate(names)]
        rows += [self.row('Mainnet',250,top+3*60,75),self.row('spot',335,top+3*60,40)]
        if kind=='duplicate':rows.append(self.row('Ethereum',150,top+12,90))
        if kind=='duplicate-header':rows.append(self.row('Network',300,300,90))
        return rows,None,geometry or self.bounds
    def overview_scope(self,frames):
        clock=SimpleNamespace(now=0)
        clock.monotonic=lambda:clock.now
        clock.sleep=lambda seconds:setattr(clock,'now',clock.now+seconds)
        iterator=iter(frames);last=frames[-1];calls=[];wheels=[]
        def capture(**kwargs):
            nonlocal last
            last=next(iterator,last);calls.append(last);return last
        self.scope.update(time=clock,app=None,report={},stage=mock.Mock(),passed=mock.Mock(),
                          desktop=SimpleNamespace(windows=lambda:[(17,'CryptoWallet')]),
                          public_rows=mock.Mock(side_effect=capture),scroll_public=mock.Mock(side_effect=lambda *args:wheels.append(len(calls))))
        return calls,wheels
    def test_overview_waits_for_three_complete_no_wheel_frames_without_relaxing_scroll_equality(self):
        calls,wheels=self.overview_scope([self.overview_frame(350),self.overview_frame(349),self.overview_frame(349),self.overview_frame(349),self.overview_frame(349)])
        self.scope['overview_layout']()
        self.assertEqual(wheels,[4])
        self.assertEqual(len(calls),5)
        self.assertTrue(self.scope['report']['overviewLayout']['wheelStable'])
        self.assertEqual(set(self.scope['report']['overviewWheelPositions']['delta'].values()),{0})
    def test_native_currency_ticker_never_adds_or_replaces_an_actual_network_row(self):
        rows,picture,bounds=self.overview_frame()
        rows=rows+[self.row('NEAR',500,590,65)]
        self.overview_scope([(rows,picture,bounds)]*4);self.scope['overview_layout']()
        self.assertEqual(self.scope['report']['overviewPositionSamples'][0]['rowCount'],9)
        self.assertTrue(self.scope['report']['overviewPositionSamples'][0]['complete'])
        missing=[row for row in rows if row[11]!='NEAR' or int(row[6])!=150]
        _,wheels=self.overview_scope([(missing,picture,bounds)])
        with self.assertRaisesRegex(RuntimeError,'bounded deadline'):self.scope['overview_layout']()
        self.assertEqual(wheels,[]);self.scope['passed'].assert_not_called()
    def test_a_network_word_crossing_into_native_balance_cannot_supply_a_row(self):
        rows,picture,bounds=self.overview_frame()
        rows=[list(row) for row in rows]
        next(row for row in rows if row[11]=='NEAR')[8]='320'
        _,wheels=self.overview_scope([(rows,picture,bounds)])
        with self.assertRaisesRegex(RuntimeError,'bounded deadline'):self.scope['overview_layout']()
        self.assertEqual(wheels,[])
    def test_full_longest_network_name_must_be_unique_unclipped_and_on_its_actual_row(self):
        rows,picture,bounds=self.overview_frame()
        hypercore=next(row for row in rows if row[11]=='HyperCore')
        matched=self.scope['longest_network_label_bounds'](rows,142,442,int(hypercore[7]))
        self.assertEqual(matched,[(150,530,375,548)])
        for fault in ('missing','truncated','other-row','cross-column','duplicate'):
            changed=[list(row) for row in rows];spot=next(row for row in changed if row[11]=='spot')
            if fault=='missing':changed.remove(spot)
            elif fault=='truncated':spot[11]='spo…'
            elif fault=='other-row':spot[7]=str(int(spot[7])+30)
            elif fault=='cross-column':spot[6]='430'
            else:changed.append(list(spot))
            _,wheels=self.overview_scope([(changed,picture,bounds)])
            with self.subTest(fault=fault),self.assertRaisesRegex(RuntimeError,'bounded deadline'):
                self.scope['overview_layout']()
            self.assertEqual(wheels,[]);self.scope['passed'].assert_not_called()
    def test_genuine_post_wheel_motion_or_window_movement_still_fails(self):
        for after in (self.overview_frame(330),self.overview_frame(350,geometry=(81,32,1440,1036))):
            self.overview_scope([self.overview_frame()]*3+[after])
            with self.subTest(after=after),self.assertRaisesRegex(RuntimeError,'moved after vertical wheel'):
                self.scope['overview_layout']()
            self.scope['passed'].assert_not_called()
            self.assertIn('before',self.scope['report']['overviewWheelPositions'])
    def test_incomplete_duplicate_or_changed_network_frames_do_not_supply_a_settled_overview(self):
        for kind in ('missing','duplicate','duplicate-header','changed'):
            _,wheels=self.overview_scope([self.overview_frame(kind=kind)])
            with self.subTest(kind=kind),self.assertRaisesRegex(RuntimeError,'bounded deadline'):
                self.scope['overview_layout']()
            self.assertEqual(wheels,[])
            self.scope['passed'].assert_not_called()
            self.assertLessEqual(len(self.scope['report']['overviewPositionSamples']),64)
    def test_missing_frame_or_geometry_change_resets_the_three_frame_baseline(self):
        for transient in (self.overview_frame(kind='missing'),self.overview_frame(geometry=(81,32,1440,1036))):
            _,wheels=self.overview_scope([self.overview_frame(),transient]+[self.overview_frame()]*4)
            self.scope['overview_layout']()
            self.assertEqual(wheels,[5])
    def test_header_network_count_requires_exact_value_before_four_independent_icons(self):
        rects=[(1200,43,1241,84),(1260,43,1301,84),(1320,43,1361,84),(1380,43,1421,84)]
        rows=[self.row('CryptoWallet',150,55,140),self.row('9',1070,55,12),self.row('networks',1090,55,90)]
        result=self.scope['account_header_observation'](rows,self.picture(rects),self.bounds)
        self.assertEqual(list(result['icons']),['Exchange','Address book','Lock wallet','Settings'])
        for changed in ([*rows[:-2],self.row('7',1070,55,12),rows[-1]],
                        [*rows[:-2],self.row('9',1250,55,12),self.row('networks',1270,55,90)],
                        [*rows[:-1],self.row('networks',1090,400,90)]):
            with self.subTest(rows=changed),self.assertRaisesRegex(RuntimeError,'count was not uniquely'):
                self.scope['account_header_observation'](changed,self.picture(rects),self.bounds)
    def test_action_phrases_require_one_send_baseline_and_reject_wrapping_or_duplicate_controls(self):
        rows=[self.row('Receive',150,220,75),self.row('address',235,220,80)]
        words=(('Send',150,360),('Track',390,360),('new',470,360),('token',515,360),('Hide',650,360),('wallet',700,360))
        rows += [self.row(word,x,y,40 if word in ('new','Hide') else 70) for word,x,y in words]
        labels=('Send','Track new token','Hide wallet')
        targets=self.scope['action_row_targets'](rows,labels)
        self.assertEqual(set(targets),set(labels));self.assertEqual(len({p[1] for p in targets.values()}),1)
        wrapped=[list(row) for row in rows];wrapped[-1][7]='410'
        for bad in (wrapped,rows+[self.row('Send',900,360,70)]):
            with self.subTest(rows=bad),self.assertRaisesRegex(RuntimeError,'one row'):
                self.scope['action_row_targets'](bad,labels)
    def test_action_row_rejects_removed_receive_and_save_qr_controls(self):
        rows=[self.row('Send',150,360,70),self.row('Hide',650,360,40),self.row('wallet',700,360,70)]
        self.assertEqual(set(self.scope['action_row_targets'](rows,('Send','Hide wallet'))),{'Send','Hide wallet'})
        for extra in ([self.row('Receive',250,360,70)],
                      [self.row('Save',880,360,40),self.row('receive',930,360,70),self.row('QR',1010,360,30)]):
            with self.subTest(extra=extra[0][11]),self.assertRaisesRegex(RuntimeError,'removed'):
                self.scope['action_row_targets'](rows+extra,('Send','Hide wallet'))
    def test_table_refresh_needs_its_complete_icon_on_the_receive_header_baseline(self):
        point,rect=self.scope['table_refresh_target'](self.headers(),self.picture([(1380,288,1421,329)]),self.bounds)
        self.assertEqual(point,(1400,308));self.assertEqual(rect,(1380,288,1421,329))
        for rects in ([],[(1380,388,1421,429)],[(1280,288,1321,329),(1380,288,1421,329)]):
            with self.subTest(rects=rects),self.assertRaisesRegex(RuntimeError,'uniquely complete'):
                self.scope['table_refresh_target'](self.headers(),self.picture(rects),self.bounds)
    def test_wallet_child_is_below_account_row_and_never_a_table_body_or_main_tab(self):
        row=self.row('Ethereum',300,235,100)
        self.assertFalse(self.scope['wallet_child_tab_observation']([row],self.bounds)['mainRowContainsWallet'])
        for rows in ([self.row('Ethereum',300,140,100)],[self.row('Ethereum',300,450,100)],[row,row]):
            with self.subTest(rows=rows),self.assertRaisesRegex(RuntimeError,'account tab row|uniquely visible'):
                self.scope['wallet_child_tab_observation'](rows,self.bounds)

    def test_account_creation_requires_one_exact_button_on_wallet_main_page(self):
        rows=[self.row('Add',150,340,35),self.row('deterministic',195,340,125),self.row('account',330,340,75)]
        point,rect=self.scope['account_add_target'](rows,self.picture([]),self.bounds)
        self.assertEqual(point,(277,349));self.assertEqual(rect,(150,340,405,358))
        header=[self.row(r[11],int(r[6]),130,int(r[8])) for r in rows]
        for changed in ([],rows+rows,header,rows[:2]):
            with self.subTest(rows=changed),self.assertRaisesRegex(RuntimeError,'Add deterministic account button'):
                self.scope['account_add_target'](changed,self.picture([(300,114,341,155)]),self.bounds)
    def test_tab_name_bounds_are_exact_in_owning_row_and_support_punctuation_separator(self):
        rows=[self.row('Main',150,130,45),self.row('wallet',203,130,75),self.row('Account',150,185,75),self.row('0',233,185,12),self.row('ETH',150,235,35),self.row('·',192,235,5),self.row('Ethereum',205,235,100)]
        self.assertEqual(self.scope['public_tab_point']('Main wallet','root',rows,self.bounds),(214,139))
        self.assertEqual(self.scope['public_tab_point']('Account 0','group',rows,self.bounds),(197,194))
        self.assertIsNone(self.scope['public_tab_point']('Main wallet','group',rows,self.bounds))
        self.assertEqual(self.scope['public_tab_point']('ETH · Ethereum','wallet',rows,self.bounds),(227,244))
        self.assertIsNone(self.scope['public_tab_point']('Ethereum','group',rows,self.bounds))
        self.assertIsNone(self.scope['public_tab_point']('Ethereum','wallet',[self.row('Ethereum',150,400,100)],self.bounds))
        with self.assertRaisesRegex(RuntimeError,'ambiguous'):
            self.scope['public_tab_point']('Ethereum','wallet',rows+[self.row('Ethereum',450,235,100)],self.bounds)
    def test_same_label_in_root_account_and_network_rows_has_distinct_ownership_at_each_font_size(self):
        for font,group_y,wallet_y in ((14,185,230),(16,185,230),(18,185,235),(20,190,240),(22,190,245),(24,190,250)):
            self.scope['appearance']['fontSize']=font
            rows=[self.row('Ethereum',300,yy,100) for yy in (130,group_y,wallet_y,450)]
            for kind,yy in (('root',130),('group',group_y),('wallet',wallet_y)):
                with self.subTest(font=font,kind=kind):
                    self.assertEqual(self.scope['public_tab_point']('Ethereum',kind,rows,self.bounds),(350,yy+9))
                    others=[row for row in rows if int(row[7])!=yy]
                    self.assertIsNone(self.scope['public_tab_point']('Ethereum',kind,others,self.bounds))
    def tab_click_fixture(self,rows):
        desktop=SimpleNamespace(secret_window=mock.Mock(return_value=False),wait=mock.Mock(return_value=(17,'CryptoWallet')),
                                geometry=mock.Mock(return_value=self.bounds),focus=mock.Mock(),click=mock.Mock(),park_pointer=mock.Mock())
        picture=self.picture([])
        capture=mock.Mock(side_effect=lambda **kwargs:(rows,picture,self.bounds) if kwargs.get('with_geometry') else rows)
        temporary=tempfile.TemporaryDirectory(prefix='wallet-public-tab-diagnostic-');self.addCleanup(temporary.cleanup)
        self.scope.update(desktop=desktop,public_rows=capture,time=SimpleNamespace(monotonic=lambda:42,sleep=mock.Mock()),
                          report={},REPORTS=pathlib.Path(temporary.name),args=SimpleNamespace(report_name='wails-test'),
                          PrivateWindowVisible=type('PrivateWindowVisible',(RuntimeError,),{}))
        return desktop,capture
    def account_words(self,yy,number='0',xx=150):
        rows=[self.row('Account',xx,yy,75),self.row(number,xx+83,yy,12)]
        rows[1][1:5]=['2','7','3','9']
        return rows
    def test_top_account_click_accepts_exact_words_in_split_ocr_blocks_only_on_account_row(self):
        rows=sum((self.account_words(yy) for yy in (130,185,235,450)),[])
        desktop,capture=self.tab_click_fixture(rows)
        self.assertEqual(self.scope['click']('Account 0',top=True),42)
        desktop.click.assert_called_once_with(197,194,button=1)
        capture.assert_called_once_with(with_picture=True,with_geometry=True)
        desktop.focus.assert_called_once_with(17)
    def test_post_setup_account_readiness_uses_guarded_exact_tab_retry_then_complete_overview(self):
        desktop,_=self.tab_click_fixture(self.account_words(450)+self.headers())
        self.scope['subprocess'].check_output.return_value=self.tab_crop_tsv()
        stage=mock.Mock()
        def ready(predicate):self.assertTrue(predicate())
        wait=mock.Mock(side_effect=ready)
        self.scope.update(stage=stage,wait=wait)
        self.scope['show_account_zero_overview']()
        stage.assert_called_once_with('Open verified Account 0 overview after wallet setup')
        desktop.click.assert_called_once_with(197,194,button=1)
        wait.assert_called_once_with(self.scope['account_overview_visible'])
        self.assertTrue(self.scope['report']['tabNavigationOCR'][0]['matched'])
    def test_post_setup_account_readiness_rejects_private_or_wrong_row_labels_before_overview_wait(self):
        for changed in ('private','wrong-row'):
            desktop,_=self.tab_click_fixture(self.account_words(450)+self.headers())
            self.scope['subprocess'].check_output.return_value=self.tab_crop_tsv('O')
            if changed=='private':desktop.secret_window.return_value=True
            wait=mock.Mock()
            self.scope.update(stage=mock.Mock(),wait=wait)
            with self.subTest(changed=changed),self.assertRaisesRegex(RuntimeError,'Unexpected dialog|native tab not found'):
                self.scope['show_account_zero_overview']()
            desktop.click.assert_not_called();wait.assert_not_called()
    def test_post_setup_account_tab_alone_does_not_establish_an_overview(self):
        desktop,_=self.tab_click_fixture(self.account_words(185))
        def not_ready(predicate):
            self.assertFalse(predicate())
            raise RuntimeError('Overview still unavailable')
        self.scope.update(stage=mock.Mock(),wait=not_ready)
        with self.assertRaisesRegex(RuntimeError,'Overview still unavailable'):
            self.scope['show_account_zero_overview']()
        desktop.click.assert_called_once_with(197,194,button=1)
    def test_top_account_click_rejects_other_rows_lookalikes_ambiguity_and_detached_index(self):
        detached=self.account_words(185);detached[1][7]='215'
        for rows in (self.account_words(130),self.account_words(235),self.account_words(450),self.account_words(185,'O'),
                     self.account_words(185,'00'),self.account_words(185)+self.account_words(185,xx=400),detached):
            desktop,_=self.tab_click_fixture(rows)
            with self.subTest(rows=rows),self.assertRaisesRegex(RuntimeError,'native tab not found|ambiguous'):
                self.scope['click']('Account 0',top=True)
            desktop.click.assert_not_called()
    def test_top_wallet_root_uses_its_own_row_even_with_split_ocr_blocks(self):
        rows=[]
        for yy in (130,185,235,450):
            words=[self.row('Main',150,yy,45),self.row('wallet',203,yy,75)]
            words[1][1:5]=['2','7','3','9'];rows+=words
        desktop,_=self.tab_click_fixture(rows)
        self.scope['click']('Main wallet',top=True)
        desktop.click.assert_called_once_with(214,139,button=1)
    def test_top_account_click_rechecks_private_state_and_window_geometry_before_input(self):
        for changed in ('private','geometry'):
            desktop,_=self.tab_click_fixture(self.account_words(185))
            if changed=='private':desktop.secret_window.return_value=True
            else:desktop.geometry.return_value=(81,32,1440,1036)
            with self.subTest(changed=changed),self.assertRaisesRegex(RuntimeError,'Unexpected dialog|moved before input'):
                self.scope['click']('Account 0',top=True)
            desktop.click.assert_not_called()
            self.scope['subprocess'].check_output.assert_not_called()
            self.assertEqual(list(self.scope['REPORTS'].iterdir()),[])
    def tab_crop_tsv(self,number='0'):
        # The group crop starts at (92,170); fourfold OCR includes a 12px border.
        words=(('Account',244,72,300,72), (number,576,72,48,72))
        return ('header\n'+''.join('\t'.join(['5','1','1','1','1',str(index),str(x),str(y),str(w),str(h),'99',word])+'\n'
                                  for index,(word,x,y,w,h) in enumerate(words,1))).encode()
    def test_same_public_frame_row_ocr_restores_exact_global_coordinates_and_owning_row(self):
        self.scope['subprocess'].check_output.return_value=self.tab_crop_tsv()
        picture=self.picture([])
        rows=self.scope['public_tab_ocr_rows'](picture,self.bounds,'group')
        self.assertEqual(self.scope['public_tab_point']('Account 0','group',rows,self.bounds),(197,194))
        self.assertIsNone(self.scope['public_tab_point']('Account 0','root',rows,self.bounds))
        call=self.scope['subprocess'].check_output.call_args
        self.assertEqual(call.args[0],['tesseract','stdin','stdout','--psm','6','tsv'])
        self.assertEqual(call.kwargs['timeout'],20)
        with Image.open(io.BytesIO(call.kwargs['input'])) as image:self.assertEqual(image.size,(5688,204))
    def test_crop_retry_requires_exact_spelling_and_never_aliases_letter_o_to_index_zero(self):
        for number in ('0','O'):
            desktop,_=self.tab_click_fixture(self.account_words(450))
            self.scope['subprocess'].check_output.return_value=self.tab_crop_tsv(number)
            if number=='0':
                self.scope['click']('Account 0',top=True)
                desktop.click.assert_called_once_with(197,194,button=1)
                self.assertTrue(self.scope['report']['tabNavigationOCR'][0]['matched'])
            else:
                with self.assertRaisesRegex(RuntimeError,'native tab not found'):self.scope['click']('Account 0',top=True)
                desktop.click.assert_not_called()
                with Image.open(self.scope['REPORTS']/'wails-test-public-navigation.png') as image:self.assertEqual(image.size,(1440,187))
    def test_modal_or_stale_window_after_crop_retry_prevents_input_and_failure_artifact(self):
        for changed in ('private','geometry'):
            desktop,_=self.tab_click_fixture(self.account_words(450))
            self.scope['subprocess'].check_output.return_value=self.tab_crop_tsv()
            if changed=='private':desktop.secret_window.side_effect=[False,True]
            else:desktop.geometry.side_effect=[self.bounds,(81,32,1440,1036)]
            with self.subTest(changed=changed),self.assertRaisesRegex(RuntimeError,'Unexpected dialog|moved before input'):
                self.scope['click']('Account 0',top=True)
            desktop.click.assert_not_called()
            self.assertEqual(list(self.scope['REPORTS'].iterdir()),[])
    def test_private_modal_before_failure_diagnostics_never_saves_navigation_pixels(self):
        desktop,_=self.tab_click_fixture(self.account_words(450))
        desktop.secret_window.side_effect=[False]*12+[True]
        with self.assertRaisesRegex(RuntimeError,'Unexpected dialog'):
            self.scope['click']('Account 0',top=True)
        desktop.click.assert_not_called()
        self.assertEqual(list(self.scope['REPORTS'].iterdir()),[])
    def test_private_modal_or_moved_window_before_publication_discards_temporary_navigation_image(self):
        for changed in ('private','geometry'):
            desktop,_=self.tab_click_fixture(self.account_words(450))
            if changed=='private':desktop.secret_window.side_effect=[False]*13+[True]
            else:desktop.geometry.side_effect=[self.bounds]*13+[(81,32,1440,1036)]
            with self.subTest(changed=changed),self.assertRaisesRegex(RuntimeError,'Unexpected dialog|moved before input'):
                self.scope['click']('Account 0',top=True)
            desktop.click.assert_not_called()
            self.assertEqual(list(self.scope['REPORTS'].iterdir()),[])
    def test_crop_rejects_unowned_image_and_diagnostics_retain_only_static_navigation_words(self):
        for geometry in ((-1,32,1440,1036),(80,32,1600,1036),(80,32,1440,1200)):
            with self.subTest(geometry=geometry),self.assertRaisesRegex(RuntimeError,'owned public capture'):
                self.scope['public_tab_ocr_rows'](self.picture([]),geometry,'group')
        self.scope['subprocess'].check_output.assert_not_called()
        rows=self.account_words(185)+[self.row('PRIVATE-CANARY',300,185,120)]+self.account_words(450)
        kept=self.scope['public_tab_static_rows'](rows,self.bounds)
        self.assertEqual([item['word'] for item in kept],['Account','0'])
    def menu_fixture(self,duplicate=False):
        rows=[self.row('Rename',230,217,70),self.row('Delete',230,260,60)]
        if duplicate:rows += [self.row('Rename',330,217,70),self.row('Delete',330,260,60)]
        picture=self.picture([])
        ImageDraw.Draw(picture).rounded_rectangle((210,199,409,298),radius=7,fill=self.scope['palette']()['surface'],outline=self.scope['palette']()['border'])
        return rows,picture
    def test_context_menu_requires_complete_outer_border_and_unique_ordered_actions(self):
        rows,picture=self.menu_fixture()
        self.assertEqual(self.scope['tab_menu_targets'](rows,picture,self.bounds,(215,194)),{'Rename':(265,226),'Delete':(260,269)})
        for kind in ('duplicate','missing','reordered','clipped','unowned'):
            words,image=self.menu_fixture(duplicate=kind=='duplicate');anchor=(215,194)
            if kind=='missing':words=words[:1]
            if kind=='reordered':words[0][7],words[1][7]=words[1][7],words[0][7]
            if kind=='clipped':ImageDraw.Draw(image).line((409,200,409,298),fill=self.scope['palette']()['surface'])
            if kind=='unowned':anchor=(215,400)
            with self.subTest(kind=kind),self.assertRaisesRegex(RuntimeError,'pair|outline|anchor'):
                self.scope['tab_menu_targets'](words,image,self.bounds,anchor)
    def test_tab_divider_above_context_menu_is_not_an_alternative_owning_top_border(self):
        rows,picture=self.menu_fixture()
        ImageDraw.Draw(picture).line((80,195,1519,195),fill=self.scope['palette']()['border'])
        self.assertEqual(self.scope['tab_menu_targets'](rows,picture,self.bounds,(215,194)),{'Rename':(265,226),'Delete':(260,269)})
    def recipient_fixture(self,shift=0,duplicate=False):
        rows=[self.row('Recipient',150,300,80),self.row('address',240,300,75)]
        rows += [self.row(word,150+i*42,410,35) for i,word in enumerate(('Enter','a','valid','recipient','address'))]
        colors=self.scope['palette']();picture=self.picture([(1300,340+shift,1344,384+shift),(1354,340+shift,1398,384+shift)])
        ImageDraw.Draw(picture).rounded_rectangle((150,340,1291,384),radius=6,fill=colors['input'],outline=colors['error'])
        if duplicate:rows += [self.row('Recipient',450,300,80),self.row('address',540,300,75)]
        return rows,picture
    def test_recipient_inline_error_keeps_input_and_both_book_buttons_aligned(self):
        rows,picture=self.recipient_fixture()
        result=self.scope['recipient_input_geometry'](rows,picture,self.bounds)
        self.assertEqual(result['input'],[150,340,1291,384]);self.assertEqual(result['bottomDifferences'],[0,0])
        for kind in ('lowered','duplicate','clipped','error-above'):
            words,image=self.recipient_fixture(shift=25 if kind=='lowered' else 0,duplicate=kind=='duplicate')
            if kind=='clipped':ImageDraw.Draw(image).line((1291,340,1291,384),fill=self.scope['palette']()['input'])
            if kind=='error-above':
                for row in words[2:]:row[7]='320'
            with self.subTest(kind=kind),self.assertRaisesRegex(RuntimeError,'aligned|below|unique'):
                self.scope['recipient_input_geometry'](words,image,self.bounds)
    def test_recipient_geometry_blurs_only_through_observed_public_heading_then_recaptures(self):
        desktop=SimpleNamespace(secret_window=mock.Mock(return_value=False),click=mock.Mock(),park_pointer=mock.Mock())
        heading=mock.Mock(return_value=(240,530));capture=mock.Mock(return_value=([],None,self.bounds));geometry=mock.Mock(return_value={'bottomDifferences':[0,0]})
        order=mock.Mock();order.attach_mock(desktop.click,'click');order.attach_mock(desktop.park_pointer,'park');order.attach_mock(capture,'capture')
        self.scope.update(desktop=desktop,public_words_position=heading,public_rows=capture,recipient_input_geometry=geometry,PrivateWindowVisible=RuntimeError,time=SimpleNamespace(sleep=mock.Mock()))
        self.assertEqual(self.scope['observe_invalid_recipient_geometry'](),{'bottomDifferences':[0,0]})
        self.assertEqual(order.mock_calls,[mock.call.click(240,530),mock.call.park(),mock.call.capture(with_picture=True,with_geometry=True)])
        for private,point in ((True,(240,530)),(False,None)):
            desktop.secret_window.return_value=private;heading.return_value=point;desktop.click.reset_mock();capture.reset_mock()
            with self.assertRaises(RuntimeError):self.scope['observe_invalid_recipient_geometry']()
            desktop.click.assert_not_called();capture.assert_not_called()

    def test_context_keyboard_chord_requires_all_keycodes_and_releases_in_reverse(self):
        events=mock.Mock();keyboard=SimpleNamespace(XStringToKeysym=lambda name:name,XKeysymToKeycode=mock.Mock(side_effect=[50,76]),XFlush=mock.Mock())
        self.scope.update(desktop=SimpleNamespace(d=17),mod=SimpleNamespace(X=keyboard,T=SimpleNamespace(XTestFakeKeyEvent=events)),time=SimpleNamespace(sleep=mock.Mock()))
        self.scope['native_tab_menu_shortcut']()
        self.assertEqual(events.call_args_list,[mock.call(17,50,1,0),mock.call(17,76,1,0),mock.call(17,76,0,0),mock.call(17,50,0,0)])
        events.reset_mock();keyboard.XKeysymToKeycode.side_effect=[50,0]
        with self.assertRaisesRegex(RuntimeError,'lacks'):
            self.scope['native_tab_menu_shortcut']()
        events.assert_not_called()


class WailsOperationalErrorDialogs(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('observed_error_code','acknowledge_error','wait_informational_cancellation')
        self.scope={'re':re}
        exec(compile(ast.Module(body=[node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name in names],type_ignores=[]),'operational-error-observation','exec'),self.scope)
        self.code='ACCOUNT_RECOVERY_INVALID_RANGE'
    def row(self,value,x,y,width=100):
        return ['5','1','1','1','1','1',str(x),str(y),str(width),'18','99',value]
    def rows(self,code=None):
        return [self.row('Operation',20,10),self.row('failed',130,10),self.row('Operation',20,70),
                self.row('Recover deterministic accounts',150,70,300),self.row('Code',20,110,45),
                self.row(code or self.code,150,110,340),self.row('Reason',20,150,70),
                self.row('Choose a count from 1 through 20. The last index must remain below 1000000.',150,150,500)]
    def test_expected_code_must_occupy_its_exact_measured_row_with_operation_and_complete_reason(self):
        self.assertEqual(self.scope['observed_error_code'](self.rows(),(self.code,),'Recover deterministic accounts',('1 through 20','last index')),self.code)
        for rows in (self.rows('UNKNOWN')+[self.row(self.code,150,200,340)],
                     [row for row in self.rows() if row[11]!='Reason'],
                     self.rows()+[self.row('Code',20,210,45)],
                     [row for row in self.rows() if not row[11].startswith('Choose')]):
            with self.subTest(rows=rows),self.assertRaisesRegex(RuntimeError,'Error dialog'):
                self.scope['observed_error_code'](rows,(self.code,),'Recover deterministic accounts',('1 through 20','last index'))
    def test_dialog_is_reobserved_after_timeout_and_only_exact_error_is_acknowledged(self):
        order=[]
        desktop=SimpleNamespace(wait=mock.Mock(),dialog_title=mock.Mock(return_value=True),accept=mock.Mock(side_effect=lambda title:order.append(('accept',title))),secret_window=mock.Mock(return_value=False))
        self.scope.update(desktop=desktop,private_rows=mock.Mock(return_value=self.rows()),time=SimpleNamespace(sleep=lambda seconds:order.append(('wait',seconds))),wait=lambda predicate,seconds:predicate(),report={})
        self.scope['acknowledge_error']((self.code,),'Recover deterministic accounts',('1 through 20',),persistent=True)
        self.assertEqual(order,[('wait',7.2),('accept','Operation failed')])
        self.assertEqual(self.scope['private_rows'].call_count,2)
        self.assertFalse(self.scope['report']['operationalErrorDialogs'][0]['rawOCRRetained'])
    def test_unexpected_error_code_cannot_be_accepted_or_repaired_from_prose(self):
        desktop=SimpleNamespace(wait=mock.Mock(),accept=mock.Mock())
        self.scope.update(desktop=desktop,private_rows=mock.Mock(return_value=self.rows('UNKNOWN')),report={})
        with self.assertRaisesRegex(RuntimeError,'expected complete'):
            self.scope['acknowledge_error']((self.code,),'Recover deterministic accounts',('1 through 20',))
        desktop.accept.assert_not_called()
    def test_cancel_requires_final_info_feedback_not_a_transient_gap_between_dialogs(self):
        statuses=mock.Mock(side_effect=[False,False,True]);results=[]
        def wait(predicate,seconds):
            for _ in range(3):
                results.append(predicate())
                if results[-1]:return
            raise RuntimeError('cancel did not finish')
        self.scope.update(desktop=SimpleNamespace(dialog_title=mock.Mock(return_value=False),secret_window=mock.Mock(return_value=False)),public_status_contains=statuses,wait=wait)
        self.scope['wait_informational_cancellation']('Reading Bybit')
        self.assertEqual(results,[False,False,True])
        self.assertEqual(statuses.call_args_list,[mock.call('Request cancelled.')]*3)
    def test_cancel_error_is_a_failure_and_is_never_automatically_accepted(self):
        rows=self.rows('REQUEST_DENIED');rows[3][11]='Reading Bybit';rows[-1][11]='The wallet rejected the operation.'
        desktop=SimpleNamespace(dialog_title=mock.Mock(return_value=True),accept=mock.Mock())
        self.scope.update(desktop=desktop,private_rows=mock.Mock(return_value=rows),wait=lambda predicate,seconds:predicate(),report={})
        with self.assertRaisesRegex(RuntimeError,'incorrectly opened'):
            self.scope['wait_informational_cancellation']('Reading Bybit')
        self.assertEqual(self.scope['report']['unexpectedCancellationError']['code'],'REQUEST_DENIED')
        desktop.accept.assert_not_called()


class WailsNearIntentsNavigation(unittest.TestCase):
    def setUp(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        names=('address_phrase_bounds','intents_header_target','intents_public_form','intents_form_markers','intents_header_ocr_rows','observe_intents_header','blur_intents_header_focus','click')
        self.scope={}
        exec(compile(ast.Module(body=[n for n in tree.body if isinstance(n,ast.FunctionDef) and n.name in names],type_ignores=[]),'public-intents-navigation','exec'),self.scope)
        self.bounds=(20,30,1200,900)
    def row(self,text,x,y,width=100,height=20):return ['5','1','1','1','1','1',str(x),str(y),str(width),str(height),'99',text]
    def header(self):return [self.row('Import',700,60,60),self.row('Near',790,60,45),self.row('intents',845,60,65)]
    def test_exact_unique_ordered_header_can_ignore_body_heading(self):
        rows=self.header()+[self.row('Near intents',50,210,130,28)]
        self.assertEqual(self.scope['intents_header_target'](rows,self.bounds),(850,70))
    def test_missing_duplicate_clipped_wrong_row_and_reversed_header_are_rejected(self):
        cases=[self.header()[1:],self.header()+self.header()[1:],self.header()+[self.row('Import',640,60,45)], [self.row('Import',950,60,60)]+self.header()[1:], [self.row('Import',700,60,60),self.row('Near intents',790,150,130)], [self.row('Import',700,60,60),self.row('Near intents',1190,60,130)]]
        for rows in cases:
            with self.assertRaises(RuntimeError):self.scope['intents_header_target'](rows,self.bounds)
    def form(self):
        return self.header()+[self.row('Near intents',50,210,130,28)]+[self.row(label,50,280+i*70,200) for i,label in enumerate(('Paying wallet','Receiving wallet','Maximum slippage','Receiving address','Refund address'))]
    def test_form_needs_one_body_heading_and_every_owned_selector_address_label(self):
        rows=self.form();self.assertTrue(self.scope['intents_public_form'](rows,self.bounds))
        for index in range(3,len(rows)):
            self.assertFalse(self.scope['intents_public_form'](rows[:index]+rows[index+1:],self.bounds))
        self.assertFalse(self.scope['intents_public_form'](rows+[self.row('Refund address',50,700,200)],self.bounds))
    def test_selector_region_excludes_lower_explanations_but_not_duplicate_controls(self):
        rows=self.form()+[self.row('Paying wallet',50,700,200),self.row('Receiving wallet',50,750,200)]
        self.assertTrue(self.scope['intents_public_form'](rows,self.bounds))
        self.assertFalse(self.scope['intents_public_form'](rows+[self.row('Paying wallet',50,320,200)],self.bounds))
        wrong=self.form();wrong[4],wrong[5]=self.row('Receiving wallet',50,280,200),self.row('Paying wallet',50,350,200)
        self.assertFalse(self.scope['intents_public_form'](wrong,self.bounds))
    def test_form_diagnostics_retain_only_bounded_authored_labels(self):
        observed=self.scope['intents_form_markers'](self.form()+[self.row('PUBLIC_ADDRESS_CANARY',50,650,200),self.row('Refund address',-10,700,100)],self.bounds)
        self.assertNotIn('PUBLIC_ADDRESS_CANARY',json.dumps(observed))
        self.assertTrue(all(set(item)=={'label','box'} and item['box'][0]>self.bounds[0] for item in observed))
        self.assertIn('Refund address',[item['label'] for item in observed])
    def test_header_retry_keeps_same_frame_exact_pair_and_lifecycle_guards(self):
        picture=Image.new('RGB',(1600,1100),'white');checks=[]
        self.scope.update(public_rows=lambda **kw:([],picture,self.bounds),verify_public_tab_frame=lambda bounds:checks.append(bounds),report={},intents_header_ocr_rows=mock.Mock(return_value=self.header()))
        point,bounds,rows=self.scope['observe_intents_header']()
        self.assertEqual(point,(850,70));self.assertEqual(checks,[self.bounds,self.bounds]);self.assertIs(self.scope['intents_header_ocr_rows'].call_args.args[0],picture)
        self.assertTrue(self.scope['report']['nearIntentsHeaderOCR'][0]['capturedPixelsOnly'])
        self.scope['intents_header_ocr_rows']=mock.Mock(return_value=[])
        with tempfile.TemporaryDirectory() as folder:
            self.scope.update(REPORTS=pathlib.Path(folder),args=SimpleNamespace(report_name='public-intents-fixture'))
            with self.assertRaisesRegex(RuntimeError,'exact ordered'):self.scope['observe_intents_header']()
            with Image.open(pathlib.Path(folder)/'public-intents-fixture-public-header.png') as stored:
                self.assertEqual(stored.size,(self.bounds[2],77))
        self.assertEqual(self.scope['intents_header_ocr_rows'].call_count,2)
    def test_header_retry_rejects_clipped_frame_before_ocr(self):
        self.scope.update(Image=Image,ImageOps=ImageOps,io=io,subprocess=SimpleNamespace(check_output=mock.Mock()),appearance={'theme':'light'})
        with self.assertRaisesRegex(RuntimeError,'exceeds owned'):
            self.scope['intents_header_ocr_rows'](Image.new('RGB',(300,200),'white'),self.bounds)
        self.scope['subprocess'].check_output.assert_not_called()
    def test_keyboard_focus_reset_clicks_only_observed_inert_body_heading(self):
        desktop=SimpleNamespace(click=mock.Mock(),park_pointer=mock.Mock())
        guard=mock.Mock()
        self.scope.update(public_rows=lambda **kw:(self.form(),None,self.bounds),verify_public_tab_frame=guard,desktop=desktop,time=SimpleNamespace(sleep=mock.Mock()))
        self.scope['blur_intents_header_focus']()
        desktop.click.assert_called_once_with(115,224);guard.assert_called_once_with(self.bounds)
        self.scope['public_rows']=lambda **kw:(self.header(),None,self.bounds)
        with self.assertRaisesRegex(RuntimeError,'body heading was not unique'):self.scope['blur_intents_header_focus']()
        desktop.click.assert_called_once()
    def test_network_near_click_never_selects_near_intents_header_word(self):
        rows=[self.row('Near',1100,60,45),self.row('intents',1155,60,65),self.row('NEAR',350,550,50)]
        desktop=SimpleNamespace(wait=lambda *args:(1,'CryptoWallet'),geometry=lambda window:self.bounds,focus=mock.Mock(),click=mock.Mock())
        self.scope.update(desktop=desktop,public_rows=lambda:rows,time=SimpleNamespace(sleep=mock.Mock(),monotonic=lambda:1))
        self.scope['click']('NEAR')
        desktop.click.assert_called_once_with(375,560,button=1)
    def test_campaign_retains_public_guards_and_never_requests_a_quote_or_approval(self):
        tree=ast.parse((ROOT/'scripts/wails-wallet-test.py').read_text())
        campaign=next(n for n in tree.body if isinstance(n,ast.FunctionDef) and n.name=='near_intents_campaign')
        source=ast.unparse(campaign)
        for guard in ('observe_intents_header','secret_window','intents_public_form','Lock wallet','unlock_with_enter'):
            self.assertIn(guard,source)
        for forbidden in ('intentsReview','intentsQuote','desktop.accept','picture.save','subprocess'):
            self.assertNotIn(forbidden,source)
        whole=(ROOT/'scripts/wails-wallet-test.py').read_text()
        self.assertIn('overview_layout()\n            near_intents_campaign(password)\n            staking_page()',whole)
        calls=[n for n in ast.walk(campaign) if isinstance(n,ast.Call) and isinstance(n.func,ast.Name) and n.func.id=='click']
        self.assertEqual([call.args[0].value for call in calls[-2:]],['Main wallet','Account 0'])


def load_tests(loader, tests, pattern):
    if not CURRENT_UI:
        return tests
    current = unittest.TestSuite()
    for case in (WailsDisplayStartup, WailsInWindowDialogs, WailsPrivateStartup, WailsMainRowCopy, WailsPublicKeyboardCopy, WailsAddressRetryPublication, WailsReceiveQR, WailsNearTokenPresentation, WailsNearNavigation, WailsPublicContractOCR, WailsAppearanceCapture, WailsOwnedServerGuard, WailsPrivateCopyNavigation, WailsEVMAssetSelector, WailsEVMContractTooltip, WailsEVMContractDecoder, WailsHostedFontFamilies, WailsAddressBookPublicObservation, WailsPrivatePhraseGrid, WailsSendAmountGeometry, WailsTONProfileRecovery, WailsExactPhraseObservation, WailsIconControls, WailsExchangeStepNavigation, WailsAccountLayout, WailsOperationalErrorDialogs, WailsNearIntentsNavigation):
        current.addTests(loader.loadTestsFromTestCase(case))
    return current


if __name__ == '__main__':
    if CURRENT_UI:
        sys.argv.remove('--current-ui')
    unittest.main()
