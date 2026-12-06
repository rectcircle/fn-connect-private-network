// SPDX-License-Identifier: GPL-2.0-only
// CO-RE minimal field declarations: runtime BTF resolves actual kernel offsets.
// No kprobes or write-path overrides: recovery/send eligibility stays in TCP.
typedef unsigned char u8;
typedef unsigned int u32;
typedef unsigned long long u64;
typedef int s32;
#define SEC(name) __attribute__((section(name), used))
#define CORE __attribute__((preserve_access_index))
#define INLINE static __attribute__((always_inline)) inline
struct sock_common {u32 skc_daddr;unsigned short skc_dport,skc_num;} CORE;
struct sock { struct sock_common __sk_common; struct {struct{int counter;} refs;} sk_wmem_alloc; unsigned long sk_pacing_rate, sk_max_pacing_rate; u32 sk_pacing_status; int sk_sndbuf, sk_wmem_queued; } CORE;
struct tcp_sock { u32 snd_cwnd,snd_cwnd_clamp,mss_cache,snd_wnd,snd_una,snd_nxt,write_seq,app_limited,packets_out; } CORE;
struct inet_connection_sock { u64 icsk_ca_priv[13]; } CORE;
struct rate_sample;
struct ack_sample;
struct tcp_congestion_ops {
 void (*init)(struct sock *);
 void (*release)(struct sock *);
 u32 (*ssthresh)(struct sock *);
 void (*cong_control)(struct sock *,u32,int,const struct rate_sample *);
 void (*set_state)(struct sock *,u8);
 u32 (*undo_cwnd)(struct sock *);
 u32 flags;
 char name[16];
} CORE;
struct config {u32 window, rate;};
struct {int (*type)[2];int (*max_entries)[1];u32 *key;struct config *value;} policy SEC(".maps");
struct {int (*type)[2];int (*max_entries)[1];u32 *key;u64 *value;} pressure_deadline SEC(".maps");
static void *(*lookup)(void *,const void *)=(void *)1;
static u64 (*now_ns)(void)=(void *)5;
static long (*update)(void*,const void*,const void*,u64)=(void*)2;
static long (*delete)(void*,const void*)=(void*)3;
struct target_status {u32 window,rate,flags,rounds;};
struct {int (*type)[9];int (*max_entries)[512];u64 *key;struct target_status *value;} targets SEC(".maps");
// Widen before multiplying: normal TCP rounds already exceed 4294 bytes.
INLINE u64 delivery_rate(u32 bytes,u64 ns){return ns?(u64)bytes*1000000000ULL/ns:0;}
INLINE u64 socket_key(struct sock*sk){return ((u64)sk->__sk_common.skc_daddr<<32)|((u64)sk->__sk_common.skc_dport<<16)|sk->__sk_common.skc_num;}

// <=104 bytes of congestion-private state. Baselines are frozen per socket.
struct control {
 u64 started, last, progress, before_ns, after_ns,pressure_ns;
 u32 before_bytes,after_bytes,last_ack;
 u32 w0,p0,r,previous,boundary,ack;
 u8 rounds,cooldown,evaluating,state,invalid,limited,high,congested,pressure_rounds;
};
_Static_assert(sizeof(struct control)<=104,"congestion private state exceeds kernel budget");
INLINE struct control *state(struct sock *sk){return (void *)((struct inet_connection_sock *)sk)->icsk_ca_priv;}
INLINE u32 window(struct control *c){u64 w=(u64)c->w0*c->r/(c->p0?c->p0:1);return w>64U*1024*1024?64U*1024*1024:(u32)w;}
INLINE u32 segments(struct sock *sk){struct control *c=state(sk);u32 mss=((struct tcp_sock *)sk)->mss_cache;u32 w=window(c);return mss?(w+mss-1)/mss:2;}
INLINE void output(struct sock *sk){
 struct control *c=state(sk);struct tcp_sock *tp=(void*)sk;
 // TCP Recovery/Loss owns the instantaneous congestion window.
 if(c->state>=2)return;
 u32 cwnd=segments(sk);tp->snd_cwnd=cwnd;
 if(!sk->sk_pacing_status)sk->sk_pacing_status=1;sk->sk_pacing_rate=c->r;
 u64 key=socket_key(sk);struct target_status value={window(c),c->r,c->invalid|(c->limited<<1)|(c->high<<2)|(c->evaluating<<3)|(c->cooldown<<4),c->rounds};update(&targets,&key,&value,0);
}
SEC("struct_ops/cf_init") void cf_init(u64 *ctx){
 struct sock *sk=(void*)ctx[0];struct control *c=state(sk);u32 zero=0;struct config *p=lookup(&policy,&zero);
 __builtin_memset(c,0,sizeof(*c));c->w0=p?p->window:4194304;c->p0=p?p->rate:5000000;c->r=c->p0;c->ack=((struct tcp_sock*)sk)->snd_una;c->boundary=((struct tcp_sock*)sk)->snd_nxt;c->started=c->last=c->progress=now_ns();c->last_ack=c->ack;output(sk);
}
INLINE void decrease(struct sock *sk){struct control *c=state(sk);if(!c->congested){u32 r=c->r/2;c->r=r<c->p0?c->p0:r;c->congested=1;}c->rounds=0;c->evaluating=0;c->invalid=1;}
SEC("struct_ops/cf_release") void cf_release(u64 *ctx){u64 key=socket_key((void*)ctx[0]);delete(&targets,&key);}
SEC("struct_ops/cf_ssthresh") u32 cf_ssthresh(u64 *ctx){struct sock*sk=(void*)ctx[0];decrease(sk);return segments(sk);}
SEC("struct_ops/cf_state") void cf_state(u64 *ctx){struct sock*sk=(void*)ctx[0];struct control*c=state(sk);u32 next=ctx[1];if(next>=2)decrease(sk);if(next==0&&c->state!=0){c->congested=0;c->invalid=1;c->rounds=0;c->cooldown=2;}c->state=next;}
SEC("struct_ops/cf_undo") u32 cf_undo(u64 *ctx){return segments((void*)ctx[0]);}
SEC("struct_ops/cf_control") void cf_control(u64 *ctx){
 struct sock *sk=(void*)ctx[0];struct control*c=state(sk);struct tcp_sock*tp=(void*)sk;u64 now=now_ns();u32 ack=tp->snd_una;
 if(c->state>=2){c->invalid=1;c->last=now;return;}
 u64 dt=now-c->last;
 if(c->high)c->pressure_ns+=dt;
 u32 zero=0;
 u64 *pressure_until=lookup(&pressure_deadline,&zero);
 c->high=(pressure_until&&now<*pressure_until)||(sk->sk_sndbuf>0 && (u64)(u32)sk->sk_wmem_alloc.refs.counter*100>=(u64)(u32)sk->sk_sndbuf*80);
 if(now-c->progress>1000000000ULL)c->invalid=1;
 if((s32)(ack-c->last_ack)>0){c->progress=now;c->last_ack=ack;}
 c->last=now;
 if(tp->app_limited||tp->snd_wnd<window(c))c->invalid=1;
 if(tp->write_seq!=tp->snd_nxt && (tp->packets_out+1>=tp->snd_cwnd || sk->sk_pacing_rate>=c->r))c->limited=1;
 // With small windows, an ACK can drain flight before this callback. Lazily
 // capture the newly transmitted boundary once snd_nxt advances, rather than
 // treating every such continuously supplied round as an empty idle round.
 if(c->boundary==c->ack&&tp->snd_nxt!=c->ack)c->boundary=tp->snd_nxt;
 if((s32)(ack-c->boundary)<0){output(sk);return;}
 u64 elapsed=now-c->started;u32 bytes=ack-c->ack;
 int pressure=elapsed&&c->pressure_ns*100>=elapsed*80;
 if(pressure){if(c->pressure_rounds<2)c->pressure_rounds++;}else{c->pressure_rounds=0;if(c->state==0)c->congested=0;}
 int valid=!pressure&&!c->invalid&&c->limited&&bytes&&elapsed&&c->boundary!=c->ack;
 if(c->pressure_rounds>=2){decrease(sk);c->cooldown=2;}
 else if(valid){
  if(c->cooldown)c->cooldown--;
  else if(c->evaluating){
   c->after_bytes+=bytes;c->after_ns+=elapsed;c->rounds++;
   if(c->rounds>=2){
    // uint32 bytes * 1e9 fits uint64; compare complete acknowledged rounds.
    u64 before=delivery_rate(c->before_bytes,c->before_ns);
    u64 after=delivery_rate(c->after_bytes,c->after_ns);
    if(after*100<before*105){c->r=c->previous<c->p0?c->p0:c->previous;c->cooldown=2;}
    c->evaluating=0;c->rounds=0;c->before_bytes=0;c->before_ns=0;
   }
  }else{
   c->before_bytes+=bytes;c->before_ns+=elapsed;c->rounds++;
   if(c->rounds>=2){
    u32 step=c->p0/10;u64 next=(u64)c->r+(step?step:1);
    u64 maxr=(u64)c->p0*(64U*1024*1024)/c->w0;
    if(maxr>250000000)maxr=250000000;
    if(next<=maxr){c->previous=c->r;c->r=next;c->evaluating=1;c->after_bytes=0;c->after_ns=0;}
    else{c->before_bytes=0;c->before_ns=0;}
    c->rounds=0;
   }
  }
 }else{
  if(c->evaluating)c->r=c->previous<c->p0?c->p0:c->previous;
  c->evaluating=0;c->rounds=0;c->before_bytes=0;c->before_ns=0;
 }
 c->ack=ack;c->boundary=tp->snd_nxt;c->started=now;c->pressure_ns=0;c->invalid=0;c->limited=0;
 output(sk);
}
SEC(".struct_ops.link") struct tcp_congestion_ops fncpn_cf={
 .init=(void*)cf_init,.release=(void*)cf_release,.ssthresh=(void*)cf_ssthresh,.cong_control=(void*)cf_control,
 .set_state=(void*)cf_state,.undo_cwnd=(void*)cf_undo,.flags=1,.name="fncpn_cf",
};
char _license[] SEC("license")="GPL";
