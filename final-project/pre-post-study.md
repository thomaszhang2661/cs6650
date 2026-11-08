有，而且相关文献正好分成三层：证明问题存在的工业实践、直接相关的系统论文、以及你可以拿来做"理论预测"的经典理论。

## 一、直接相关的系统论文

**Preble**（Srivatsa et al., ICLR 2025）是和你的题目最接近的一篇。它指出已有的 KV cache 复用工作都局限在单 GPU 优化，而生产环境的 LLM 服务天然是分布式的；Preble 设计了一套同时优化 KV 状态复用和计算负载均衡的分布式调度系统，用了新的调度算法和分层调度机制。它的核心算法叫 E2，即"利用 + 探索"（Exploitation + Exploration），把负载均衡和前缀缓存共享放在一起设计；当某个热门前缀的负载超过单个 GPU 的承受能力时，还会把这个前缀复制到多个 GPU 上。这篇是你的"相关工作"主干，也可以作为对照基线。论文和代码：https://arxiv.org/abs/2407.00023

另外两篇是背景必读：PagedAttention / vLLM（Kwon et al., SOSP 2023）讲清楚 KV cache 在单机上怎么管理；SGLang（Zheng et al., NeurIPS 2024）提出了 RadixAttention，用基数树做前缀复用。再往外延伸可以看 Llumnix（OSDI 2024，跨实例的动态请求迁移）和 Mooncake（FAST 2025，以 KV cache 为中心的分离式架构），但这两篇偏重，提案阶段不必细读。

## 二、经典理论（你"探究本质"的部分）

**Consistent Hashing with Bounded Loads**（Mirrokni, Thorup, Zadimoghaddam, SODA 2018）。普通一致性哈希的负载均衡并不比随机分配好，n 个客户端配 n 台服务器时，预计会有很多服务器被压到 Θ(log n / log log n) 的负载；这篇论文在只移动期望常数个客户端的代价下，保证最大负载为 2。方法是设定一个平衡参数 c = 1+ε，要求任何节点的负载不超过 ⌈cm/n⌉，这个 ε 就是你实验里要扫描的那个旋钮。它也有真实落地的证据：Google 的博客提到，Vimeo 应用这个思路后缓存带宽降低了将近 8 倍，消除了一个扩展瓶颈。论文：https://arxiv.org/abs/1608.01350

**How Useful Is Old Information?**（Mitzenmacher, IEEE TPDS 2000）。这篇是你"多网关 + 陈旧负载信息"实验的理论基础。它最重要的结论是：很少量的队列长度信息就非常有用，比如让任务在随机挑出的两个处理器中选负载较轻的那个，在很大的参数范围内都极其有效；相反，全局信息如果使用不当反而会损害性能，信息过时时把任务发往"看起来最空"的服务器会显著拖慢系统。论文的建模方法也很合你的胃口：它考察处理器数目趋于无穷的极限系统，并证明这个极限能准确描述足够大的系统，模拟显示即便处理器不多时也相当准确，本质上就是平均场近似，你会觉得很亲切。https://www.eecs.harvard.edu/~michaelm/abstracts/tpds2000.html

配套可读的还有 Mitzenmacher 的 _The Power of Two Choices in Randomized Load Balancing_（IEEE TPDS 2001）、Azar 等人的 _Balanced Allocations_（STOC 1994，两个选择理论的源头）、Karger 等人 1997 年提出一致性哈希的原始论文，以及 Dean 与 Barroso 的 _The Tail at Scale_（CACM 2013，讲尾延迟为什么在大规模系统里被放大）。

## 三、证明"问题确实存在"的工业证据

提案要求用文档证明问题存在，llm-d 的材料最合适。它是一个 Kubernetes 原生的分布式推理框架，根据 KV cache 局部性、前缀、会话亲和性、负载等信息路由请求。最有说服力的是它博客里的一组对比：只看前缀的打分器经常把副本压垮，请求成功率只有约 55%，而"前缀 + 负载"的组合在所有 QPS 下都保持 100% 成功。这恰好就是你要研究的那个矛盾的现实版本。另外，它的 KV cache 管理模块是一个可插拔的 Go 包，跟课程用 Go 完全对得上，可以参考它的接口设计。https://llm-d.ai/blog/intelligent-inference-scheduling-with-llm-d

## 阅读顺序建议

提案下周就要交，不需要全读。先读 Preble 的引言和 llm-d 那篇博客（用来写"问题与利益相关者"），再读 Mirrokni 论文的前两节和 Mitzenmacher 论文的摘要与结论（用来写"如何评估"和理论预测）。真正推导理论模型可以留到 11 月组队之后。
