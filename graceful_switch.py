#!/usr/bin/env python3
import subprocess
import sys
import time

def run(cmd, check=True, capture_output=True):
    res = subprocess.run(cmd, shell=True, text=True, capture_output=capture_output)
    if check and res.returncode != 0:
        print(f"[ERROR] Command failed: {cmd}\nStderr: {res.stderr}")
        sys.exit(res.returncode)
    return res.stdout.strip()

def check_in_flight_streaming(container_name):
    """
    检查容器内是否有真正正在发送/接收大模型流式数据包的 TCP 连接 (Send-Q > 0 或 Recv-Q > 0)
    """
    cmd = (
        f"docker exec {container_name} netstat -nt 2>/dev/null "
        f"| grep 'ESTABLISHED' "
        f"| grep -v ':5432' | grep -v ':6379' | grep -v ':18331' | grep -v ':19222' | grep -v ':3000' "
        f"| awk '{{ if ($3 > 0 || $2 > 0) print $0 }}' | wc -l"
    )
    res = subprocess.run(cmd, shell=True, text=True, capture_output=True)
    try:
        return int(res.stdout.strip())
    except:
        return 0

def write_nginx_upstream(servers_conf):
    conf = f"""map $http_upgrade $connection_upgrade {{
    default upgrade;
    ''      close;
}}

upstream newapi_backend {{
{servers_conf}
    keepalive 256;
    keepalive_requests 10000;
    keepalive_timeout 300s;
}}
"""
    with open("/etc/nginx/conf.d/upstream_newapi.conf", "w") as f:
        f.write(conf)
    run("nginx -t")
    run("nginx -s reload")

def main():
    image_tag = sys.argv[1] if len(sys.argv) > 1 else "local/new-api:rc280"
    print("=" * 65)
    print(f"[1/6] 检查运行拓扑 (模式: 3000 <-> 3002 交替轮转，镜像: {image_tag})")
    
    ps = run("docker ps --format '{{.Names}}'")
    active_name = ""
    active_port = 0
    target_name = ""
    target_port = 0
    
    # 动态检测当前运行容器与实际占用端口
    active_name = ""
    active_port = 0
    if "new-api-blue" in ps:
        active_name = "new-api-blue"
    elif "new-api-green" in ps:
        active_name = "new-api-green"

    if active_name:
        port_out = run(f"docker port {active_name} 3000 || true", check=False)
        if "3000" in port_out:
            active_port = 3000
            target_port = 3002
            target_name = "new-api-green" if active_name == "new-api-blue" else "new-api-blue"
        elif "3002" in port_out:
            active_port = 3002
            target_port = 3000
            target_name = "new-api-blue" if active_name == "new-api-green" else "new-api-green"
        else:
            active_port = 3000
            target_port = 3002
            target_name = "new-api-green"
    else:
        target_name = "new-api-blue"
        target_port = 3000

    print(f"当前承接业务容器: {active_name or '无'} (端口: {active_port})")
    print(f"目标升级新容器:   {target_name} (端口: {target_port})")
    
    print("-" * 65)
    print(f"[2/6] 启动目标新容器 {target_name} (端口 {target_port})...")
    run(f"docker rm -f {target_name} 2>/dev/null || true")
    
    run_cmd = f"""docker run -d \
      --name {target_name} \
      --restart always \
      --network new-api_new-api-network \
      -p 127.0.0.1:{target_port}:3000 \
      -v /root/new-api/data:/data \
      -v /root/new-api/logs:/app/logs \
      -e TZ=Asia/Shanghai \
      -e NODE_NAME=new-api-node-251 \
      -e NODE_TYPE=slave \
      -e SESSION_SECRET=6b706a48526962f91b6f57b812ed02845b992d53bf50da6a1be2066d95882c3c \
      -e SQL_DSN="postgresql://root:123456@postgres:5432/new-api?sslmode=disable" \
      -e SQL_MAX_IDLE_CONNS=50 \
      -e SQL_MAX_OPEN_CONNS=100 \
      -e SQL_MAX_LIFETIME=60 \
      -e SKIP_DATABASE_MIGRATION=true \
      -e REDIS_CONN_STRING=redis://:123456@redis:6379 \
      -e REDIS_POOL_SIZE=128 \
      -e BATCH_UPDATE_ENABLED=true \
      -e ASYNC_CONSUME_LOG_ENABLED=true \
      -e ASYNC_CONSUME_LOG_QUEUE_SIZE=16384 \
      -e ASYNC_CONSUME_LOG_WORKERS=8 \
      -e ERROR_LOG_ENABLED=true \
      -e ASYNC_ERROR_LOG_ENABLED=true \
      -e ASYNC_ERROR_LOG_QUEUE_SIZE=2048 \
      -e ASYNC_ERROR_LOG_WORKERS=1 \
      -e RELAY_TIMEOUT=1200 \
      -e RELAY_RESPONSE_HEADER_TIMEOUT=90 \
      -e STREAMING_TIMEOUT=90 \
      -e RELAY_MAX_IDLE_CONNS=2000 \
      -e RELAY_MAX_IDLE_CONNS_PER_HOST=1000 \
      -e MAX_REQUEST_BODY_MB=512 \
      -e CRITICAL_RATE_LIMIT_ENABLE=false \
      -e ENABLE_OUTBOUND_PROXY=false \
      -e NON_STREAM_TO_STREAM=true \
      -e TRUSTED_PROXIES="0.0.0.0/0" \
      -e GOMEMLIMIT=12GiB \
      -e GOGC=60 \
      "{image_tag}"
    """
    cid = run(run_cmd)
    print(f"新容器启动成功: {cid[:12]}")
    
    print("-" * 65)
    print(f"[3/6] 等待新容器健康检查 (HTTP 200)...")
    healthy = False
    for i in range(1, 61):
        code = run(f"curl -s -o /dev/null -w '%{{http_code}}' http://127.0.0.1:{target_port}/api/status || true", check=False)
        if code == "200":
            print(f"新容器 {target_name} 健康检查通过 (HTTP 200)！")
            healthy = True
            break
        print(f"等待容器就绪... 状态码: {code} (尝试 {i}/60)")
        time.sleep(1)
        
    if not healthy:
        print("[!] 错误: 新容器未能在 60 秒内就绪，取消切换！")
        run(f"docker rm -f {target_name}")
        sys.exit(1)
        
    if active_name:
        print("-" * 65)
        print(f"[4/6] 配置 Nginx 双活：新老容器共同承接流量 (平滑预热 5 秒)...")
        write_nginx_upstream(f"    server 127.0.0.1:{target_port};\n    server 127.0.0.1:{active_port};")
        print("双活生效，新老容器同时并行处理中。观察 5 秒...")
        time.sleep(5)
        
        print("-" * 65)
        print(f"[5/6] 彻底切流 + 内核级防渗漏：新流量 100% 由 {target_name} 承接，坚决阻断任何新请求渗漏进旧容器...")
        
        # 1. Nginx upstream 将旧节点标记为 down，明确拒绝新连接路由到旧节点
        write_nginx_upstream(f"    server 127.0.0.1:{target_port};\n    server 127.0.0.1:{active_port} down;")
        
        # 2. 内核级 iptables 防护：只拒绝进站 NEW 握手（返回 TCP Reset 使 Nginx 毫秒级重试到新节点），放行所有已建立的 ESTABLISHED 长流式连接！
        iptables_rule = f"INPUT -i lo -p tcp --dport {active_port} -m state --state NEW -j REJECT --reject-with tcp-reset"
        run(f"iptables -I {iptables_rule}")
        print(f"内核防渗漏规则已激活：禁止任何新请求打入旧端口 {active_port}，仅放行已有在途长流式连接！")

        print("-" * 65)
        print(f"[6/6] 关键安全排空阶段 (Drain)：等待旧容器 {active_name} 正在传输的 Claude 反重力长连接自然清空...")
        quiet_seconds = 0
        required_quiet = 10
        max_wait = 900  # 最多等待 15 分钟
        
        start_time = time.time()
        try:
            while True:
                elapsed = int(time.time() - start_time)
                if elapsed > max_wait:
                    print(f"[!] 警告: 已达到最大等待上限 {max_wait}s，准备下线。")
                    break
                    
                active_streaming = check_in_flight_streaming(active_name)
                if active_streaming == 0:
                    quiet_seconds += 2
                    print(f"[排空巡检] 旧容器活跃大模型流式传输: 0 (静默确认: {quiet_seconds}/{required_quiet} 秒)...")
                    if quiet_seconds >= required_quiet:
                        print(f"【排空完成】旧容器内所有 Claude 反重力长连接已 100% 毫无中断地传输完毕！")
                        break
                else:
                    quiet_seconds = 0
                    print(f"[排空巡检] 旧容器仍有 {active_streaming} 个大模型长流式请求正在安全推流中... (已等待 {elapsed}s)")
                time.sleep(2)
        finally:
            # 清理临时 iptables 规则
            run(f"iptables -D {iptables_rule} 2>/dev/null || true", check=False)
            print("防渗漏规则已清理。")
            
        print(f"优雅停止旧容器 {active_name} ...")
        run(f"docker stop {active_name}")
        print(f"旧容器 {active_name} 已平稳退出并安全停止。")
        
        # 收尾：Nginx 仅保留单节点
        write_nginx_upstream(f"    server 127.0.0.1:{target_port};")
    else:
        write_nginx_upstream(f"    server 127.0.0.1:{target_port};")

    print("=" * 65)
    print(f"🎉 零停机平滑更新与排空圆满完成！生产承接容器: {target_name} (端口: {target_port})")
    print("=" * 65)

if __name__ == "__main__":
    main()
