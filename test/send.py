"""Streamt eine WAV-Datei per AirPlay (klassisch) an den Container: send.py IP datei.wav"""
import asyncio, sys, pyatv
from pyatv.const import Protocol
from pyatv.settings import AirPlayVersion
from pyatv.storage.memory_storage import MemoryStorage

async def main(ip, path):
    loop = asyncio.get_running_loop(); st = MemoryStorage()
    conf = (await pyatv.scan(loop, hosts=[ip], storage=st))[0]
    (await st.get_settings(conf)).protocols.raop.protocol_version = AirPlayVersion.V1
    atv = await pyatv.connect(conf, loop, protocol=Protocol.RAOP, storage=st)
    print("streame", flush=True)
    try: await atv.stream.stream_file(path)
    finally: await asyncio.gather(*atv.close())
    print("fertig", flush=True)
asyncio.run(main(*sys.argv[1:]))
