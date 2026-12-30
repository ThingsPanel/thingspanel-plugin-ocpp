import tempfile,pathlib,json,unittest
from fixture import frames,materialize,first,fresh,peer_count_from_save,same_timestamp
from preflight import checked,local_files
class TestFixture(unittest.TestCase):
 def test_fixed_wire_and_separate_credentials(self):
  with tempfile.TemporaryDirectory() as temp:
   d=pathlib.Path(temp)/'fixtures';materialize(d);first(d)
   pw=(d/'station.env').read_text().split('=',1)[1].strip();tok=(d/'bridge.env').read_text().split('=',1)[1].strip();self.assertNotEqual(pw,tok)
   self.assertEqual(json.loads((d/'stations.json').read_text())['LAB-CP16']['password'],pw)
   f=[json.loads(x) for x in (d/'first.jsonl').read_text().splitlines()]
   self.assertEqual([x[2] for x in f],['BootNotification','Heartbeat','StatusNotification','MeterValues'])
   self.assertNotIn('transactionId',f[-1][3]);self.assertEqual(f[-1][3]['meterValue'][0]['sampledValue'][0]['value'],'1.25')
   self.assertEqual(f[-1][3]['meterValue'][0]['sampledValue'][1]['value'],'7200')
   self.assertEqual(frames('2026-12-30T00:00:00Z',5000)[-1][3]['meterValue'][0]['sampledValue'][1]['value'],'5000')
 def test_exact_peer_counter_parser(self):
  s="[5:100] -A OCP123 -d 172.31.219.240/32 -p tcp -m tcp --dport 9220 -j ACCEPT"
  self.assertEqual(peer_count_from_save(s,"OCP123","172.31.219.240"),5)
  with self.assertRaises(ValueError):peer_count_from_save(s+s,"OCP123","172.31.219.240")
  self.assertTrue(same_timestamp("2026-12-30T00:00:00.120Z","2026-12-30T00:00:00.12Z"))
 def test_default_hold(self):
  p=json.loads((pathlib.Path(__file__).parent/'pins.HOLD.json').read_text())
  with self.assertRaisesRegex(ValueError,'HOLD'):checked(p)
if __name__=='__main__':unittest.main()
