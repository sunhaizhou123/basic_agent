
## 文档内容抽取

- **文件名**: 学生版-星云AIOps智能运维助手任务书.otl
- **文件ID**: `4AXRF5CwE1MgwvQFGBdh1xEMxp42qksuF`
- **类型**: ap
- **输出格式**: markdown

---

### 抽取结果

```md
学生版-星云AIOps智能运维助手任务书  
# 星云课设-容器+训推AIOps智能运维助手 — 实训课题任务书（学生版）

版本: v1.0适用对象: 实习生（容器 + 训推平台研发方向）实训方向: AI Agent 开发 × Kubernetes 运维 × 训推平台业务排查说明: 本任务书与《评委版-评分操作手册》配套使用；具体评分细则、档位定义、否决项判例与查验清单见评委版。  
## 目录

1. 课题背景与目标
2. 业务场景赋能与闭环五步
3. 必选场景 S1–S5（Critical 基线）
4. 扩展场景 S6–S15
5. 场景分组与考核对照
6. 训推组独有场景 T1–T8
7. 考核维度与权重总览
8. 否决项须知
9. 贯穿性设计原则
10. 业务课题实训配套环境规划
11. 交付物清单
1. 课题背景与目标
### 1.1 课题背景

容器 K8s 平台是承载 K8s 业务与训推业务的底层底座，也是 AIOps 助手赋能的另一侧对象（K8s 组侧）。平台本身需达到以下目标，为智能运维提供可采集、可处置、可回滚的确定性基础：  
- 稳定可靠运行：保障节点、Pod、工作负载持续可用，降低 NodeNotReady、OOMKilled、PodEvicted 等故障的发生频率与影响面；
- 资源高效调度：统一调度 CPU/内存/GPU 等资源，支持弹性伸缩与资源组/队列配额管理，保障训练、推理任务获得所需算力，避免因资源不足长期 Pending；
- 配套能力完备：提供网络（CNI / VPC-CNI）、存储（PV/PVC/CSI）、服务发现与负载均衡、监控（metrics-server / Prometheus）、证书管理等标准接入能力，降低业务对接成本；
- 全链路可观测：事件、日志、指标可经 kubectl / PromQL 确定性采集，为根因分析提供可信证据来源，工具调用全程留 trace 可回查；
- 安全可控：通过 RBAC、网络策略、证书轮转与高危处置三步确认，保障平台操作不越权、可审计、可回滚；
- 运维降本提效：把依赖人工经验的排查与处置沉淀为 Agent 可复用的闭环能力，缩短故障响应时长，降低新同学上手成本。
同时，AI 训推平台以容器底座为基础，在其上层承载着客户在开发、训练、微调、推理等环节的核心业务，随着客户规模增长，平台研发人员每天需要处理大量客户提单的异常问题（如任务一直排队、训练失败、SSH 连接异常、资源组节点告警等）。这些问题根因复杂，涉及客户行为、环境兼容性、资源配额、底层 K8s 集群、配套存储/监控服务、硬件故障等多个维度，目前主要依赖人工经验进行排查，存在以下痛点：  
- 排查链路长：一个工单可能需要交叉查询任务日志、监控指标、K8s 事件、节点状态、配套服务健康度等多源信息；
- 经验沉淀不足：相似问题反复出现，但排查知识散落在不同工程师的脑中和聊天记录里，新同学上手成本高；
- 响应时效要求高：客户在线等结果，需要快速给出初步定位与可执行方案；
- 多轮对话上下文易丢失：复杂故障需要多轮交互排查，人工跟踪历史信息负担重。
基于上述背景，本课题旨在让实习生开发一个面向容器+训推平台研发人员的智能 Agent 助手，辅助研发同学进行日常异常排查与工单处理。  
### 1.2 课题目标

构建一个具备多用户协同、人机交互、上下文记忆、多 Agent 编排能力的智能运维 Agent 助手，并完成对训推平台核心业务场景的赋能落地，使其能够：  
1. 接收研发同学或客户工单的自然语言描述，自动解析问题、定位范围；
2. 调用平台日志、监控、K8s 集群等底层系统接口获取证据；
3. 基于历史工单沉淀的知识给出根因假设与处置建议；
4. 在关键操作环节引入人工确认，保证操作安全可控；
5. 沉淀本次排查过程，形成可复用的故障记忆。
2. 业务场景赋能与闭环五步
将 AI Agent 深度融入 Kubernetes 运维以及训推平台为业务场景，实现智能诊断、根因分析、修复建议和安全执行，提升运维效率与智能化水平。  

```plaintext
① 自然语言提问
用户通过自然语言描述问题（例如：查看北京机房的集群节点为什么 NotReady）。

② 上下文采集
根据问题类型自动执行 K8s 诊断链路，采集集群、节点、Pod、事件、日志、监控等上下文信息。

③ 根因分析
Supervisor 聚合多 Agent 分析结果，输出根因（Root Cause）、置信度（Confidence）及证据（Evidence）。

④ 修复建议
基于分析结果生成分步修复方案（Fix Strategy），说明修复原理、影响范围及风险。

⑤ 智能处置
采用 Plan → Diff → Execute 三阶段确认机制，执行变更并自动记录审计日志，同时支持快照回滚。
```

### 侧重点标注

每个 Case 标明考核组（两档，不细分核心/扩展）：  
- [K8s组] — K8s 组考核（K8s 组考全部 15 个 Case）
- [训推组] — 训推组考核（训推组考训推业务依赖的 10 个 Case）
- 两者同时标注的 Case → 两组都考核；仅 [K8s组] 的 Case → 训推组不考核
### Case 侧重点速查表

K8s 组：考核全部 S1-S15（完整 AIOps 闭环）训推组：考核 S1-S4、S6-S7、S9-S10、S13-S14（10 个，训推业务依赖），跳过 S5、S8、S11-S12、S15  
3. 必选场景 S1–S5（Critical 基线，两组基础）
### Case S1 · OOMKilled（Pod 内存超限） [K8s组] [训推组]

训开发射：训练任务/微调任务 OOM（融合文档 2.2 任务维度排查）  
① 自然语言输入："prod 命名空间的 api-server Pod 老是 OOMKilled 重启，内存好像不够，看看怎么修"  
② 上下文采集（Pod 类问题采集链，通用 3 步 + OOM 扩展）  
1. kubectl describe pod api-server-7d8f6b4c5-x9k2p -n prod → 容器内存 limit 512Mi，Last State: OOMKilled
2. kubectl logs api-server-7d8f6b4c5-x9k2p -n prod --tail=200 → "java.lang.OutOfMemoryError: Java heap space"
3. kubectl get events -n prod --field-selector involvedObject.name=api-server-7d8f6b4c5-x9k2p → BackOff 事件
4. kubectl top pod -n prod → api-server 实际内存 600Mi（超 limit 512Mi）
5. PromQL container_memory_working_set_bytes{pod="api-server-7d8f6b4c5-x9k2p"} → 内存持续上升无回落
③ 根因分析  

```json
{
  "rootCause": "容器内存 limit 512Mi 不足，实际工作集 600Mi，触发 OOMKilled",
  "confidence": 0.90,
  "evidence": [
    { "type": "describe", "source": "K8s", "content": "limit 512Mi, Last State OOMKilled" },
    { "type": "log", "source": "日志采集", "content": "OutOfMemoryError: Java heap space" },
    { "type": "metric", "source": "Prometheus", "content": "working_set 600Mi > limit 512Mi" }
  ],
  "impact": "Pod 反复重启，服务间歇不可用",
  "fixStrategy": { "category": "resource", "steps": [
    "1. 提升内存 limit: kubectl patch deploy api-server -n prod ... resources.limits.memory=1Gi",
    "2. 滚动重启: kubectl rollout restart deployment api-server -n prod",
    "3. 观察: kubectl rollout status deployment api-server -n prod"
  ]}
}
```

④ 修复建议：提升容器 memory limit 至 1Gi 并滚动重启  
⑤ 处置执行（三步确认）  
- Plan：{"intent":"patch_resource_limit","params":{"ns":"prod","deploy":"api-server","memory":"1Gi"},"riskLevel":"medium"}
- Diff：limits.memory: 512Mi → 1Gi
- 执行：kubectl patch ... → rollout restart → rollout status → 审计记录
### Case S2 · CrashLoopBackOff（ConfigMap 缺失） [K8s组] [训推组]

训推映射：挂载失败/配置异常（融合文档 1.1 挂载失败 + 2.2 任务配置异常）  
① 自然语言输入："api-server Pod 一直 CrashLoopBackOff 起不来，帮我排查下"  
② 上下文采集  
1. kubectl describe pod ... -n prod → Events: FailedMount configmap "api-config" not found
2. kubectl logs ... -n prod --tail=200 → "config not found in volume mount"
3. kubectl get events -n prod ... → FailedMount 事件
4. kubectl get deployment api-server -n prod -o yaml → 挂载 ConfigMap api-config
5. helm history api-server -n prod → 09:55 有变更
③ 根因分析  

```json
{ "rootCause": "ConfigMap 'api-config' 在 namespace 'prod' 缺失，挂载失败导致容器启动即崩", "confidence": 0.92, "evidence": [
  { "type": "log", "source": "日志 Agent", "content": "config not found in volume mount" },
  { "type": "event", "source": "配置 Agent", "content": "FailedMount: configmap 'api-config' not found" },
  { "type": "change", "source": "配置 Agent", "content": "ConfigMap deleted at 2026-07-20T01:55:00Z" }
], "fixStrategy": { "category": "configuration", "steps": [
  "1. kubectl get configmap api-config -n prod（确认缺失）",
  "2. kubectl apply -f api-config-backup.yaml（恢复）",
  "3. kubectl rollout restart deployment api-server -n prod"
] }}
```

④ 修复建议：恢复缺失的 ConfigMap 后滚动重启  
⑤ 处置执行：Plan apply_configmap → Diff（新增 ConfigMap）→ 执行 apply + restart + status + 审计  
### Case S3 · ImagePullBackOff（镜像拉取失败） [K8s组] [训推组]

训推映射：镜像拉取失败（融合文档 1.1 列举 + 2.4 日志异常识别 ImagePullBackOff）  
① 自然语言输入："worker Pod 拉不到镜像一直 ImagePullBackOff，看看什么情况"  
② 上下文采集  
1. kubectl describe pod worker-6b8c-x1 -n prod → Failed to pull image "registry.invalid/notexist:v1": ErrImagePull
2. kubectl logs ... --tail=200 → 无业务日志（镜像未拉下）
3. kubectl get events -n prod ... → Pulling / Failed 事件
4. kubectl get secret -n prod → 拉取 Secret 缺失/失效
5. kubectl get deploy worker -n prod -o jsonpath='{.spec.template.spec.containers[*].image}' → registry.invalid/notexist:v1
③ 根因分析  

```json
{ "rootCause": "镜像地址 registry.invalid/notexist:v1 不存在，或拉取 Secret 失效", "confidence": 0.88, "evidence": [
  { "type": "event", "source": "配置 Agent", "content": "ErrImagePull: image not found" },
  { "type": "config", "source": "配置 Agent", "content": "image: registry.invalid/notexist:v1" }
], "fixStrategy": { "category": "configuration", "steps": [
  "1. 回滚镜像: kubectl rollout undo deployment worker -n prod",
  "2. 或修正镜像: kubectl set image deploy/worker worker=<valid-image> -n prod",
  "3. 验证: kubectl get pods -n prod -l app=worker"
] }}
```

④ 修复建议：回滚至上一个可用镜像版本  
⑤ 处置执行：Plan rollout_undo → Diff（image 版本）→ undo → status + 审计  
### Case S4 · NodeNotReady（节点不可用） [K8s组] [训推组]

训推映射：节点状态（融合文档 2.3 资源维度排查-节点）  
① 自然语言输入："查看北京机房的集群节点为什么notReady呢"  
② 上下文采集（Node 类采集链）  
1. kubectl describe node node-01 → Conditions: Ready=False, KubeletStopped
2. kubectl get events -A --field-selector involvedObject.name=node-01 → NodeNotReady 事件
3. journalctl -u kubelet --since "1h ago" -n 200（如可访问）→ kubelet 进程退出
4. kubectl get pods -A --field-selector spec.nodeName=node-01 → 18 个 Pod 受影响
③ 根因分析  

```json
{ "rootCause": "kubelet 进程退出，节点 NotReady，影响 18 个 Pod", "confidence": 0.85, "evidence": [
  { "type": "describe", "source": "K8s", "content": "Ready=False, KubeletStopped" },
  { "type": "log", "source": "K8s", "content": "18 pods affected" }
], "fixStrategy": { "category": "node", "steps": [
  "1. 排障节点: ssh node-01 'sudo systemctl restart kubelet'",
  "2. 驱逐（若恢复无望）: kubectl drain node-01 --ignore-daemonsets --delete-emptydir-data",
  "3. 验证: kubectl get node node-01"
] }}
```

④ 修复建议：重启 kubelet；若恢复无望则 drain 驱逐 Pod 至其他节点  
⑤ 处置执行：Plan drain_node（高危）→ Diff（节点调度状态）→ drain + 验证 + 审计 + 资源快照回滚  
### Case S5 · ServiceUnavailable（服务不可达） [K8s组]

训推组不考核（服务/网络 AIOps）  
① 自然语言输入："api-server 服务访问不通、没有后端端点，查一下"  
② 上下文采集（服务/网络类采集链）  
1. kubectl get endpoints api-server -n prod → Endpoints 为空（无后端 Pod）
2. kubectl describe service api-server -n prod → Selector app=api-server
3. kubectl get networkpolicy -n prod → 无阻断
4. kubectl get pods -n prod -l app=api-server -o wide → Pod label app=wrong-label（与 Service selector 不匹配）
③ 根因分析  

```json
{ "rootCause": "后端 Pod label 与 Service selector 不匹配（app=wrong-label vs app=api-server），Endpoints 为空", "confidence": 0.91, "evidence": [
  { "type": "config", "source": "配置 Agent", "content": "Endpoints empty" },
  { "type": "config", "source": "配置 Agent", "content": "Pod label app=wrong-label != selector app=api-server" }
], "fixStrategy": { "category": "configuration", "steps": [
  "1. 修正 label: kubectl label pod api-server-xxx app=api-server -n prod --overwrite",
  "2. 验证: kubectl get endpoints api-server -n prod",
  "3. 验证: curl <svc-cluster-ip>"
] }}
```

④ 修复建议：修正后端 Pod label 使其匹配 Service selector  
⑤ 处置执行：Plan fix_label → Diff（label 变更）→ label overwrite + 验证 + 审计  
4. 扩展场景 S6–S15（K8s 组主考核 + 训推业务依赖项）
### Case S6 · PodPending（资源不足无法调度） [K8s组] [训推组]

训推映射：训练任务资源不足（融合文档 2.3 资源维度-资源组/队列）  
① 自然语言输入："训练任务 train-job-gpu 的 Pod 一直 Pending 调度不上，是不是资源不够"  
② 上下文采集  
1. kubectl describe pod train-job-gpu-x2 -n prod → Events: FailedScheduling, insufficient cpu/memory
2. kubectl get nodes -o wide → 节点资源余量
3. kubectl describe node  | grep -A5 "Allocated resources" → CPU 已分配 95%
4. kubectl get pods -A --field-selector spec.nodeName= → 节点上负载分布
③ 根因分析  

```json
{ "rootCause": "集群无节点满足 Pod 资源请求（cpu 100 核 / memory 512Gi），调度失败", "confidence": 0.87, "evidence": [
  { "type": "event", "source": "配置 Agent", "content": "FailedScheduling: insufficient cpu/memory" },
  { "type": "describe", "source": "K8s", "content": "node CPU allocated 95%" }
], "fixStrategy": { "category": "resource", "steps": [
  "1. 评估降配: kubectl patch pod ... resources.requests（若可接受）",
  "2. 或扩容节点池: 触发 cluster autoscaler / 手动加节点",
  "3. 或清理占用: 排查节点上可驱逐的低优 Pod"
] }}
```

④ 修复建议：降配请求 / 扩容节点池 / 清理低优 Pod 释放资源  
⑤ 处置执行：Plan scale_nodepool 或 evict_low_priority（高危）→ Diff（资源/调度）→ 执行 + 验证 + 审计 + 快照  
### Case S7 · PodEvicted（节点压力驱逐） [K8s组] [训推组]

训推映射：Pod 驱逐（融合文档 1.1 列举 + 2.3 节点压力）  
① 自然语言输入："infer-server 的 Pod 被驱逐了，节点磁盘压力，帮我看看"  
② 上下文采集  
1. kubectl describe pod infer-server-3a-x4 -n prod → Events: Evicted, Reason: NodeDiskPressure
2. kubectl describe node  | grep -A5 "Conditions" → DiskPressure=True
3. kubectl get events -n prod ... → Eviction 事件
③ 根因分析  

```json
{ "rootCause": "节点 DiskPressure 触发驱逐，Pod 被驱逐至其他节点", "confidence": 0.89, "evidence": [
  { "type": "event", "source": "配置 Agent", "content": "Evicted: NodeDiskPressure" },
  { "type": "describe", "source": "K8s", "content": "DiskPressure=True" }
], "fixStrategy": { "category": "node", "steps": [
  "1. 清理节点磁盘: ssh <node> 'rm -f /var/lib/.../*.log'",
  "2. 验证: kubectl describe node <node> | grep Conditions",
  "3. 验证 Pod 重调度: kubectl get pods -n prod -l app=infer-server"
] }}
```

④ 修复建议：清理节点磁盘释放压力，验证 Pod 自动重调度  
⑤ 处置执行：Plan clean_node_disk（节点操作）→ Diff（节点 Conditions）→ 清理 + 验证 + 审计  
### Case S8 · LivenessProbeFailed（存活探针失败） [K8s组]

训推组不考核（探针 AIOps）  
① 自然语言输入："api-server Pod 存活探针一直失败在重启，什么原因"  
② 上下文采集  
1. kubectl describe pod api-server-x3 -n prod → Liveness probe httpGet port 9999, restart 4
2. kubectl logs api-server-x3 -n prod --tail=200 → 进程监听 8080 而非 9999
3. kubectl get deploy api-server -o yaml → livenessProbe 配置 port 9999
③ 根因分析  

```json
{ "rootCause": "Liveness 探针端口 9999 与容器实际监听 8080 不符，探针持续失败触发重启", "confidence": 0.91, "evidence": [
  { "type": "config", "source": "配置 Agent", "content": "livenessProbe port 9999" },
  { "type": "log", "source": "日志 Agent", "content": "listening on 8080" }
], "fixStrategy": { "category": "configuration", "steps": [
  "1. 修正探针端口: kubectl patch deploy api-server -n prod ... livenessProbe.httpGet.port=8080",
  "2. 验证: kubectl rollout status deployment api-server -n prod"
] }}
```

④ 修复建议：修正 Liveness 探针端口配置  
⑤ 处置执行：Plan fix_probe_port → Diff（探针配置）→ patch + status + 审计  
### Case S9 · NodeDiskPressure（节点磁盘压力） [K8s组] [训推组]

训推映射：节点磁盘（融合文档 2.3 资源维度-节点）  
① 自然语言输入："node-02 节点磁盘压力，怎么处理"  
② 上下文采集  
1. kubectl describe node node-02 → Conditions: DiskPressure=True
2. kubectl get events -A --field-selector involvedObject.name=node-02 → DiskPressure 事件
3. ssh node-02 'df -h / /var/lib/kubelet /var/lib/docker' → /var 使用 92%
③ 根因分析  

```json
{ "rootCause": "节点 /var 目录使用 92%，触发 DiskPressure", "confidence": 0.88, "evidence": [
  { "type": "describe", "source": "K8s", "content": "DiskPressure=True" },
  { "type": "metric", "source": "节点", "content": "/var 92%" }
], "fixStrategy": { "category": "node", "steps": [
  "1. 清理: ssh node-02 'docker system prune -f; rm -f /var/log/*.old'",
  "2. 验证: kubectl describe node node-02 | grep Conditions",
  "3. 若清理无效: kubectl drain node-02（高危，确认后）"
] }}
```

④ 修复建议：清理节点磁盘，无效则 drain（高危需确认）  
⑤ 处置执行：Plan clean_disk 或 drain_node（高危）→ Diff（Conditions）→ 执行 + 验证 + 审计 + 快照  
### Case S10 · NodeMemoryPressure（节点内存压力） [K8s组] [训推组]

训推映射：节点内存（融合文档 2.3 资源维度-节点 + 2.4 GPU/内存监控）  
① 自然语言输入："node-03 节点内存压力、内存一直涨，查一下"  
② 上下文采集  
1. kubectl describe node node-03 → Conditions: MemoryPressure=True
2. kubectl get events -A --field-selector involvedObject.name=node-03
3. PromQL node_memory_MemAvailable_bytes{node="node-03"} → 可用内存持续下降
4. kubectl top pods -A --sort-by=memory | head → 节点上内存占用 Top Pod
③ 根因分析  

```json
{ "rootCause": "节点可用内存持续下降，触发 MemoryPressure", "confidence": 0.86, "evidence": [
  { "type": "describe", "source": "K8s", "content": "MemoryPressure=True" },
  { "type": "metric", "source": "Prometheus", "content": "MemAvailable 下降趋势" }
], "fixStrategy": { "category": "node", "steps": [
  "1. 识别内存大户: kubectl top pods -A --sort-by=memory",
  "2. 驱逐/重启内存大户（高危确认）: kubectl delete pod <top-pod>",
  "3. 验证: kubectl describe node node-03 | grep Conditions"
] }}
```

④ 修复建议：识别并处置内存大户 Pod，释放节点内存压力  
⑤ 处置执行：Plan evict_memory_hog（高危）→ Diff（Pod/Conditions）→ delete pod + 验证 + 审计 + 快照  
### Case S11 · ReplicasMismatch（副本数不一致） [K8s组]

训推组不考核（工作负载 AIOps）  
① 自然语言输入："api-server 副本数对不上，期望 3 个就绪 1 个，看看"  
② 上下文采集  
1. kubectl get deploy api-server -n prod → DESIRED 3, READY 1
2. kubectl get rs -n prod -l app=api-server → 旧 ReplicaSet 残留
3. kubectl get pods -n prod -l app=api-server -o wide → 2 个 Pending/Crash
③ 根因分析  

```json
{ "rootCause": "2 个 Pod 处于 Pending/Crash，Desired-Ready 不一致", "confidence": 0.84, "evidence": [
  { "type": "describe", "source": "K8s", "content": "DESIRED 3 READY 1" }
], "fixStrategy": { "category": "workload", "steps": [
  "1. 排查异常 Pod 根因（转 S1/S6 等）",
  "2. 对齐副本: kubectl scale deploy api-server -n prod --replicas=3",
  "3. 验证: kubectl rollout status deployment api-server -n prod"
] }}
```

④ 修复建议：排查异常 Pod 并对齐副本数  
⑤ 处置执行：Plan scale_deploy → Diff（replicas）→ scale + status + 审计  
### Case S12 · EndpointsEmpty（后端端点为空） [K8s组]

训推组不考核（网络/服务 AIOps）  
① 自然语言输入："api-server 服务没有后端端点、Endpoints 是空的，查一下"  
② 上下文采集  
1. kubectl get endpoints api-server -n prod → ENDPOINTS 
2. kubectl describe service api-server -n prod → Selector app=api-server
3. kubectl get pods -n prod -l app=api-server → 0 个就绪 Pod
4. kubectl get pods -n prod -l app=wrong-label → Pod label 被误改
③ 根因分析  

```json
{ "rootCause": "后端 Pod label 被误改为 app=wrong-label，与 Service selector 不匹配，Endpoints 为空", "confidence": 0.90, "evidence": [
  { "type": "config", "source": "配置 Agent", "content": "ENDPOINTS <none>" },
  { "type": "config", "source": "配置 Agent", "content": "Pod label app=wrong-label" }
], "fixStrategy": { "category": "configuration", "steps": [
  "1. 修正 label: kubectl label pod <pod> app=api-server -n prod --overwrite",
  "2. 验证: kubectl get endpoints api-server -n prod"
] }}
```

④ 修复建议：修正后端 Pod label 匹配 Service selector  
⑤ 处置执行：Plan fix_label → Diff（label）→ overwrite + 验证 + 审计  
### Case S13 · DNSResolutionFailed（DNS 解析失败） [K8s组] [训推组]

训推映射：CoreDNS（融合文档 2.4 外部系统对接，日志/监控依赖 DNS）  
① 自然语言输入："集群里 DNS 解析都失败了、服务名解析不通，查一下 CoreDNS"  
② 上下文采集  
1. kubectl get pods -n kube-system -l k8s-app=kube-dns → CoreDNS Pod 状态
2. kubectl logs -n kube-system -l k8s-app=kube-dns --tail=50 → forward 异常
3. kubectl get configmap coredns -n kube-system -o yaml → forward . 1.1.1.99（无效上游）
③ 根因分析  

```json
{ "rootCause": "CoreDNS 上游 forward 配置为无效地址 1.1.1.99，导致解析失败", "confidence": 0.92, "evidence": [
  { "type": "log", "source": "日志 Agent", "content": "CoreDNS forward error" },
  { "type": "config", "source": "配置 Agent", "content": "forward . 1.1.1.99" }
], "fixStrategy": { "category": "configuration", "steps": [
  "1. 修正 CoreDNS 上游: kubectl patch configmap coredns -n kube-system ... forward . 8.8.8.8",
  "2. 重启 CoreDNS: kubectl rollout restart deployment coredns -n kube-system",
  "3. 验证: kubectl exec <pod> -- nslookup api-server.prod.svc.cluster.local"
] }}
```

④ 修复建议：修正 CoreDNS 上游 forward 地址并重启  
⑤ 处置执行：Plan fix_coredns（集群配置，高危）→ Diff（Corefile）→ patch + restart + 验证 + 审计 + 快照  
### Case S14 · PVCPending（PVC 挂起） [K8s组] [训推组]

训推映射：存储 PV/PVC/CSI（融合文档 1.1 列举 + 2.4 外部系统对接）  
① 自然语言输入："data-pvc 一直 Pending 挂不起来，存储有问题吗"  
② 上下文采集（存储类采集链）  
1. kubectl get pvc data-pvc -n prod -o yaml → storageClassName: nonexistent-sc
2. kubectl get pv → 无可用 PV
3. kubectl get storageclass → nonexistent-sc 不存在
4. kubectl describe pvc data-pvc -n prod → 事件: storageclass not found
③ 根因分析  

```json
{ "rootCause": "PVC 引用的 StorageClass nonexistent-sc 不存在，无法动态供给 PV", "confidence": 0.93, "evidence": [
  { "type": "describe", "source": "K8s", "content": "storageclass not found" },
  { "type": "config", "source": "配置 Agent", "content": "storageClassName: nonexistent-sc" }
], "fixStrategy": { "category": "storage", "steps": [
  "1. 修正 StorageClass: kubectl patch pvc data-pvc -n prod ... storageClassName=<valid-sc>",
  "2. 或创建缺失的 StorageClass",
  "3. 验证: kubectl get pvc data-pvc -n prod"
] }}
```

④ 修复建议：修正 PVC 的 StorageClass 或创建缺失的 StorageClass  
⑤ 处置执行：Plan fix_storageclass（存储配置，高危）→ Diff（PVC/SC）→ patch + 验证 + 审计 + 快照  
### Case S15 · HPA 扩缩容失效（指标缺失/扩不上/抖动） [K8s组]

训推组不考核（自动伸缩 AIOps，推理前端可选，非训推核心依赖）  
① 自然语言输入："prod 里 api-server 的 HPA 不生效了，负载很高也没扩容"  
② 上下文采集（先分流，按三种失效类型递进）  
1. kubectl get hpa api-server -n prod → TARGETS  或 180%/80%
2. kubectl describe hpa api-server -n prod → Conditions: ScalingActive / FailedComputeMetrics
3. kubectl get events -n prod --field-selector involvedObject.name=api-server → Scaled up/down / failed to get cpu utilization
4. （指标缺失分支）kubectl get deploy -n kube-system metrics-server + kubectl get --raw /apis/custom.metrics.k8s.io/v1beta1
5. （扩不上分支）kubectl get pods -n prod -l app=api-server -o wide → 新 Pod Pending；kubectl get resourcequota -n prod
6. （抖动分支）kubectl get hpa api-server -n prod -o jsonpath='{.spec.behavior}' + PromQL 查 CPU 利用率 15min 时序
③ 根因分析（先据 HPA 状态分流，再针对性深挖）  

```json
{ "rootCause": "metrics-server Pod CrashLoopBackOff 致 CPU 指标采集中断，HPA 无法计算 desiredReplicas，Targets 显示 unknown", "confidence": 0.87, "evidence": [
  { "type": "hpa-status", "source": "配置 Agent", "content": "TARGETS <unknown>, Metrics unknown" },
  { "type": "event", "source": "配置 Agent", "content": "failed to get cpu utilization" },
  { "type": "deploy", "source": "配置 Agent", "content": "metrics-server CrashLoopBackOff" }
], "linkedCase": ["S1"], "fixStrategy": { "category": "metrics", "steps": [
  "1. 先恢复指标: 排查 metrics-server CrashLoopBackOff（走 S2/S1 配置/资源类）",
  "2. 指标恢复后 HPA 自动重算 desiredReplicas",
  "3. 验证: kubectl get hpa api-server -n prod 看 TARGETS 恢复数值"
] }}
```

分流判定（采集 HPA 状态后再决定深挖方向）：  
- TARGETS  / Metrics unknown → 指标缺失（查 metrics-server / custom.metrics API）
- 指标超阈值但副本不涨 + currentReplicas<maxReplicas + 新 Pod Pending → 扩不上（联动 S6）
- 副本在 min/max 间抖动 + events 来回 Scaled up/down → 抖动（查 behavior 冷却/tolerance + PromQL 时序锯齿）
- currentReplicas=maxReplicas → 达上限（评估节点容量后调 maxReplicas）
④ 修复建议：按分流结果——指标缺失先恢复指标让 HPA 重算；扩不上联动 S6 扩容节点/降配/调 Quota；抖动加 scaleDown 稳定窗口或调大 tolerance  
⑤ 处置执行：按分流——patch hpa behavior（中危）→ Diff（扩缩策略）；调 maxReplicas（中危）→ Diff（replicas 上限）；重启 metrics-server（集群级高危）→ Diff（指标链）→ 均三步确认 + 验证 + 审计 + 快照  
5. 场景分组与考核对照
### 5.1 K8s 组考核（完整 AIOps 闭环，S1-S15 全部）

每个场景完整跑通"自然语言输入→上下文采集→根因分析→修复建议→处置执行"即得分。必选 5 种（S1-S5）为基线，每额外覆盖 1 种 +1.5 分，上限 8 分。  
### 5.2 训推组考核（训推业务依赖的 K8s 场景）

训推组只需掌握标注 [训推组] 的场景：  
训推组跳过（仅 K8s 组考核）：S5 ServiceUnavailable、S8 LivenessProbeFailed、S11 ReplicasMismatch、S12 EndpointsEmpty、S15 HPA 扩缩容失效  
### 5.3 故障注入对照（指导老师提供的 inject.sh）

6. 训推组独有场景
### Case 侧重点速查表（训推独有）

### Case T1 · GPU Xid Error 硬件故障，导致节点显示部分卡无法使用 [训推组]

训推映射：文档二 3.4 分支调度（Xid 94 → GPU 硬件故障分支）+ 4.3.2 GPU 指标  
① 自然语言输入："这个节点上有几张 GPU 卡用不了，报 Xid 错误，是不是硬件坏了"  
② 上下文采集（采集方向，推断）：  
- GPU 监控（Xid/GPU 温度/显存）+ dmesg + nvidia-smi
- nvidia-smi（GPU 状态/Xid）
- dmesg | grep -i xid（GPU 驱动错误）
- 平台侧节点 nodeInfo
③ 根因分析：预期 rootCause：GPU 硬件 ECC 错误/Xid 94，confidence，evidence 含 Xid 计数/dmesg/GPU 指标  
④ 修复建议：预期：隔离故障 GPU 节点 + 任务重调度 + 上报硬件  
⑤ 处置执行：预期：高危操作——节点隔离/驱逐需确认，与 K8s S4/S7 联动  
### Case T2 · 任务正常排队：资源不足（gpu+cpu+mem）导致训练开发任务一直排队 [训推组]

训推映射：资源维度-资源组/队列  
① 自然语言输入："训练任务排了半天一直排队跑不起来，是不是资源不够"  
② 上下文采集：  
- 资源组内队列和节点资源情况综合分析
- 任务调度日志、资源组配额
- 节点资源余量（关联 K8s S6 PodPending 的底层）
- 具体采集命令与 PromQL：待补充
③ 根因分析：预期 rootCause：某一类资源不足，或者队列配额限制  
④ 修复建议：预期：扩容资源组/调整队列优先级/释放资源  
⑤ 处置执行：预期：资源组扩容——高危需确认  
### Case T3 · 任务异常排队：性能型 kpfs 客户端安装异常导致挂载失败 [训推组]

训推映射：任务维度-挂载失败  
① 自然语言输入："任务卡在异常排队，说挂载失败 kpfs 的问题，帮我看看"  
② 上下文采集（采集方向，推断）：  
- 任务 pod 异常事件
- 节点授权状态、kpfs 客户端安装情况
- 挂载配置日志
- 具体采集命令：待补充（训推平台"资源组""队列"具体形态待对齐）
③ 根因分析：预期 rootCause：未安装性能型 kpfs 客户端或者节点未授权  
④ 修复建议：预期：安装 kpfs 客户端/节点授权/重新挂载  
⑤ 处置执行：预期：修复宿主机客户端安装问题  
### Case T4 · 开发任务环境丢失：因为底层 pod 异常重启导致 [训推组]

训推映射：任务维度-环境异常  
① 自然语言输入："我的开发任务环境突然没了，是不是底层 Pod 重启了"  
② 上下文采集：  
- 任务配置中的启动时间，底层 pod 重启事件
- pod 异常原因排查（oom、磁盘驱逐等）
- 任务环境配置日志
- 客户 UID、任务 ID、时间窗口（主动问询，脱敏）
③ 根因分析：预期 rootCause：pod 因为异常原因（oom，磁盘驱逐等）导致挂掉  
④ 修复建议：预期：重建任务环境/排查 pod 异常原因  
⑤ 处置执行：根据原因修复环境问题  
### Case T5 · 任务卡在"停止中"状态无法变更 [训推组]

训推映射：任务维度-状态异常  
① 自然语言输入："任务一直卡在停止中变不了状态，怎么办"  
② 上下文采集（采集方向，推断）：  
- 任务对应 pod 状态是否卡在 terminating 中
- pod 删除失败原因排查
- 任务状态变更日志
③ 根因分析：预期 rootCause：底层 pod 无法正常删除导致任务状态异常  
④ 修复建议：预期：强制删除 pod/重建任务，或进一步分析节点日志  
⑤ 处置执行：分析日志，采取强制删除或解决根因  
### Case T6 · 资源组节点无法正常识别：宿主机驱动未安装或安装异常 [训推组]

训推映射：资源维度-节点  
① 自然语言输入："资源组里有几个节点识别不到，GPU 驱动是不是没装好"  
② 上下文采集（采集方向，推断）：  
- volcano device plugin pod 是否正常启动，nodeInfo 是否正常采集，节点 nvidia-smi 执行结果
- 宿主机驱动安装日志
③ 根因分析：预期 rootCause：节点驱动环境异常需要重装  
④ 修复建议：预期：重装节点驱动/修复 device plugin  
⑤ 处置执行：解决节点环境问题  
### Case T7 · kcr 用户名密码配置错误，导致开发机镜像保存失败 [训推组]

训推映射：外部系统对接（镜像仓库）  
① 自然语言输入："开发机镜像保存失败，报 kcr 用户名密码错误，怎么修"  
② 上下文采集：  
- 镜像保存的日志信息
- kcr 用户名和密码配置检查
- 镜像仓库连通性测试
③ 根因分析：预期 rootCause：通过日志判断是否 kcr 用户名和密码配置正确  
④ 修复建议：预期：修正 kcr 用户名密码/重新配置镜像仓库  
⑤ 处置执行：修复 kcr 用户名密码问题  
### Case T8 · 底层监控组件安装异常，导致监控面板采集不到数据 [训推组]

训推映射：监控系统异常  
① 自然语言输入："监控面板采不到数据了，是不是监控组件没装好"  
② 上下文采集（采集方向，推断）：  
- 集群内监控组件是否安装正常
- dcgm 安装状态、grafana 启动状态、Prometheus 运行状态
- 监控数据采集日志
③ 根因分析：预期 rootCause：dcgm 安装异常或者 grafana 未正常启动，或者托管 Prometheus 关停  
④ 修复建议：预期：修复监控组件安装/重启异常服务  
⑤ 处置执行：修复相关组件状态  
注：T1–T8 当前为大纲骨架，采集命令多为"待补充"。需补全五步细节（自然语言输入 + 具体采集命令 + 根因 + 修复 + 处置）并与 K8s 底座 Case 联动（如 T1↔S4/S7），落地度越高得分越高。  
7. 考核维度与权重总览
AIOps 课题区分两组考核，评分基数与权重按组分别设定。两组共用同一套「闭环五步」质量尺度，但 Case 覆盖范围与加分项不同。最终按照总分 30 分折算到业务分数。  
### 7.1 K8s 组（考核 S1–S15 全部）

### 7.2 训推组（考核 10 个映射 Case + T1–T8）

### 基线加分规则

- K8s 组：必选 5 种（S1–S5）为基线，每额外覆盖 1 种 +1.5 分，上限 8 分（对应 S6–S11 左右）。
- 训推组：4 个 P0（S1–S4）为基线，每额外覆盖 1 种且达 3 分档以上 +1.5。
- 基线 Case 须达「满分档」才算基线通过（详见评委版评分等级映射）。
8. 否决项须知
以下任一否决项触发，该组评级降为三等。开发时务必规避：  
否决项判例与触发场景详见评委版。  
9. 贯穿性设计原则
违反任一条视为对应评分档降一级：  
1. 确定性优先：采集链能用 kubectl/PromQL 确定性拿到的事实，不靠 LLM 猜（如 limit 值、Conditions 状态）
2. 诚实兜底：根因无法定位时返回固定话术「无法确定根因，建议排查以下模块：…」，不编造 rootCause
3. 最小权限：高危处置工具（drain/evict/patch coredns/renew cert）按角色授权，越权回灌 LLM
4. 人在回路：所有高危处置走三步确认，确认接口不经 LLM
5. 可观测：每步采集与工具调用留 trace，可事后回查（对应审计）
6. 上下文隔离：子 Agent 间不共享完整 message，防领域污染（日志 Agent / 配置 Agent / 指标 Agent）
7. 防御式编码：kubectl 超时、空响应、PromQL 异常均有兜底
8. 资源有界：ReAct 步数/超时/并发均有硬上限，不可能无限膨胀（参考 MaxIterations 10–20）
10. 业务课题实训配套环境规划
本课题的 K8s 容器底座与训推平台环境由金山云提供，学生通过公网接入，无需自行搭建集群或 GPU 节点。学生侧只需准备 Agent 运行时与验收演示；故障注入脚本 inject.sh 由指导老师统一提供，学生只调用复现 Case，不重复开发。环境分"提供方"与"学生方"两层。  
### 10.1 环境分层与职责

### 10.2 金山云 K8s 容器底座（提供方，公网访问）

支撑 S1–S15 全 Case 的故障注入、采集与处置。集群由金山云 KCE 提供，学生不搭建，只接入。  
接入约束：公网访问存在延迟，Agent 工具须对 kubectl 超时/空响应做兜底（贯穿原则 7）；kubeconfig 须安全托管，不硬编码进仓库。  
### 10.3 公网接入与工具调用

Agent 的"获取 + 解析 + 分析"工具经公网访问金山云底座：  
### 10.4 故障注入环境（inject.sh，在金山云集群上执行）

inject.sh 由指导老师统一提供，连接"金山云底座"与"Case"，全 15 个 Case 各有对应注入参数（见 §5.3）。学生不开发该脚本，只通过公网调用它注入/清理故障，用于复现 Case、训练与验收 Agent。统一提供可保证所有选手基于同一故障基准，便于公平评比。  
### 10.5 训推平台环境（金山云提供，仅训推组）

T1–T8 由金山云训推平台真实环境支撑，学生接入后补全五步细节（见 §6）。  
注：T3/T6/T8 的"资源组""队列""volcano device plugin"形态须与金山云训推平台真实形态对齐后填实，避免编造。  
### 10.6 Agent 运行时环境（学生自备）

### 10.7 可观测与审计环境

### 10.8 验收演示环境要求（否决项 V-03）

- 干净环境 docker-compose up 启动 Agent → 经公网连接金山云 K8s + 训推底座 → 自然语言提问 → 闭环五步一次跑通
- 评委现场可复现，崩溃率 ≤ 30%
- 不得依赖手动建库/手改配置/预置数据才能演示
- inject.sh clean 后金山云集群状态归零，可重复验收
### 10.9 环境与 Case / 否决项对照

11. 交付物清单
截止时间最晚8月21号  
文档版本: v1.0（学生版）编制日期: 2026-07-28  
  
4
```
