import asyncio
import socket
import struct

LOCAL_HOST = '0.0.0.0'
LOCAL_PORT = 11080

REMOTE_HOST = '15.204.89.179'
REMOTE_PORT = 1261
REMOTE_USER = b'OVH3786'
REMOTE_PASS = b'xmm8a5xHMlMw9sQx3e'

async def pipe(reader, writer):
    try:
        while not reader.at_eof():
            data = await reader.read(65536)
            if not data:
                break
            writer.write(data)
            await writer.drain()
    except Exception:
        pass
    finally:
        writer.close()

async def handle_client(client_reader, client_writer):
    remote_reader, remote_writer = None, None
    try:
        # 1. 客户端 SOCKS5 握手
        ver, nmethods = struct.unpack('!BB', await client_reader.readexactly(2))
        methods = await client_reader.readexactly(nmethods)
        client_writer.write(b'\x05\x00') # 无需认证
        await client_writer.drain()

        # 2. 客户端请求 (CONNECT)
        ver, cmd, rsv, atyp = struct.unpack('!BBBB', await client_reader.readexactly(4))
        if atyp == 1: # IPv4
            dest_addr = await client_reader.readexactly(4)
            dest_port = await client_reader.readexactly(2)
            dest_raw = b'\x01' + dest_addr + dest_port
            dom = b''
        elif atyp == 3: # Domain
            dom_len = (await client_reader.readexactly(1))[0]
            dom = await client_reader.readexactly(dom_len)
            dest_port = await client_reader.readexactly(2)
            dest_raw = b'\x03' + bytes([dom_len]) + dom + dest_port
        elif atyp == 4: # IPv6
            dest_addr = await client_reader.readexactly(16)
            dest_port = await client_reader.readexactly(2)
            dest_raw = b'\x04' + dest_addr + dest_port
            dom = b''
        else:
            client_writer.close()
            return

        # 直连分流：如果目标是 tk1688.com，直接由 147 本地发包
        if atyp == 3 and b'tk1688' in dom:
            port = struct.unpack('!H', dest_port)[0]
            host = dom.decode('utf-8', errors='ignore')
            remote_reader, remote_writer = await asyncio.open_connection(host, port)
            client_writer.write(b'\x05\x00\x00\x01\x00\x00\x00\x00\x00\x00')
            await client_writer.drain()
            await asyncio.gather(
                pipe(client_reader, remote_writer),
                pipe(remote_reader, client_writer)
            )
            return

        # 3. 连接远端认证 SOCKS5
        remote_reader, remote_writer = await asyncio.open_connection(REMOTE_HOST, REMOTE_PORT)
        # 发送支持账号密码认证 (0x02)
        remote_writer.write(b'\x05\x01\x02')
        await remote_writer.drain()
        r_ver, r_method = struct.unpack('!BB', await remote_reader.readexactly(2))
        if r_method != 2:
            raise Exception('Remote rejected user/pass auth method')
        
        # 发送账号密码
        auth_pkg = b'\x01' + bytes([len(REMOTE_USER)]) + REMOTE_USER + bytes([len(REMOTE_PASS)]) + REMOTE_PASS
        remote_writer.write(auth_pkg)
        await remote_writer.drain()
        sub_ver, auth_status = struct.unpack('!BB', await remote_reader.readexactly(2))
        if auth_status != 0:
            raise Exception('Remote auth failed')

        # 发送 CONNECT 请求
        remote_writer.write(b'\x05\x01\x00' + dest_raw)
        await remote_writer.drain()

        # 远端回复
        reply = await remote_reader.readexactly(4)
        if reply[1] != 0:
            client_writer.write(reply + b'\x00\x00\x00\x00\x00\x00')
            await client_writer.drain()
            client_writer.close()
            return

        # 跳过远端绑定的地址
        r_atyp = reply[3]
        if r_atyp == 1: await remote_reader.readexactly(6)
        elif r_atyp == 3:
            l = (await remote_reader.readexactly(1))[0]
            await remote_reader.readexactly(l + 2)
        elif r_atyp == 4: await remote_reader.readexactly(18)

        # 回复客户端成功
        client_writer.write(b'\x05\x00\x00\x01\x00\x00\x00\x00\x00\x00')
        await client_writer.drain()

        # 双向转发
        await asyncio.gather(
            pipe(client_reader, remote_writer),
            pipe(remote_reader, client_writer)
        )
    except Exception as e:
        pass
    finally:
        client_writer.close()
        if remote_writer:
            remote_writer.close()

async def main():
    server = await asyncio.start_server(handle_client, LOCAL_HOST, LOCAL_PORT)
    print(f'SOCKS5 bridge running on {LOCAL_HOST}:{LOCAL_PORT} -> {REMOTE_HOST}:{REMOTE_PORT}')
    async with server:
        await server.serve_forever()

if __name__ == '__main__':
    asyncio.run(main())
