#include "lv2_api.hpp"
#include "core.hpp"
#include "convolution.hpp"
#include "audio_guard.hpp"
#include "response.hpp"
#include "profile_cache.hpp"
#include "state_snapshot.hpp"
#include <algorithm>
#include <array>
#include <atomic>
#include <cmath>
#include <cstring>
#include <cstdlib>
#include <new>
#include <stdexcept>
namespace {
constexpr char uri[]="urn:resomatcha:lv2";
constexpr unsigned P=1024;
using resomatcha::rt::Bank;
using Path=std::array<char,P>;
struct Request{Path source{},target{};resomatcha::ProfileDigest sourcePin{},targetPin{};int ref=0,profileGain=0,autoTrim=0;float limit=12;int morph=0,morphWeight=100,reliable=0,balanced=0,regularized=0;float floorDb=-40;};

struct Atom{uint32_t size,type;};
constexpr uint32_t pad(uint32_t n){return (n+7)&~7u;}
const void* feature(const LV2_Feature*const* f,const char*u){if(f)for(;*f;++f)if(!strcmp((*f)->URI,u))return (*f)->data;return nullptr;}
bool extract_string(const char* x,size_t n,size_t maxLen,size_t& outLen) noexcept {
 if(!x)return false;
 while(n>0&&x[n-1]=='\0')--n;
 if(n>maxLen||strnlen(x,n)!=n)return false;
 outLen=n;return true;
}
struct Plugin{
 double rate;const LV2_Worker_Schedule* scheduler; uint32_t seq,obj,blank,path,urid,set,get,prop,val,src,dst,stateChanged,plotKey,vectorType,floatType,stringType,sourceHashKey,targetHashKey;
 const float *in=nullptr,*enabled=nullptr,*weight=nullptr,*gain=nullptr,*mixMode=nullptr,*algorithm=nullptr,*gain_mode=nullptr,*limit=nullptr,*safety=nullptr,*regularization=nullptr,*regularizationFloor=nullptr,*reliable=nullptr,*balance=nullptr;
 float *out=nullptr,*latency=nullptr,*status=nullptr,*length=nullptr,*trimOut=nullptr,*morphApplied=nullptr;
 const Atom* control=nullptr;Atom* notify=nullptr;
 Request desired{},submitted{},activeRequest{},nextRequest{};resomatcha::ProfileCache sourceCache,targetCache;resomatcha::lv2::StateSnapshot<P> committedPaths;resomatcha::ProfileDigest resultSourceHash{},resultTargetHash{},nextSourceHash{},nextTargetHash{},activeSourceHash{},activeTargetHash{};
 // Three fixed banks: two audio slots and one exclusively owned by the worker.
 Bank bankStorage[3];Bank* banks[2]{&bankStorage[0],&bankStorage[1]};Bank* result=&bankStorage[2];resomatcha::rt::Engine engine;unsigned active=0,fade=0,fadeLen;float wet=0,g=1,engaged=0;
 resomatcha::response::Curve curves[2]{resomatcha::response::unity(),resomatcha::response::unity()},resultCurve=resomatcha::response::unity();bool bankMorph[2]{false,false},plotPending=false;unsigned plotWait=0;int activeMorphWeight=100,nextMorphWeight=100;bool pending=false,dirty=false,resultOk=false,resultReady=false,report=true,stateReport=false;std::atomic<bool> completed{false};int state=0;float resultTrim=0,activeTrim=0,nextTrim=0;
 Plugin(double r,const LV2_URID_Map*m,const LV2_Worker_Schedule*w):rate(r),scheduler(w),fadeLen(unsigned(r*.02)){auto map=[&](const char*s){return m->map(m->handle,s);};seq=map("http://lv2plug.in/ns/ext/atom#Sequence");obj=map("http://lv2plug.in/ns/ext/atom#Object");blank=map("http://lv2plug.in/ns/ext/atom#Blank");path=map("http://lv2plug.in/ns/ext/atom#Path");urid=map("http://lv2plug.in/ns/ext/atom#URID");set=map("http://lv2plug.in/ns/ext/patch#Set");get=map("http://lv2plug.in/ns/ext/patch#Get");prop=map("http://lv2plug.in/ns/ext/patch#property");val=map("http://lv2plug.in/ns/ext/patch#value");src=map("urn:resomatcha:sourceProfile");dst=map("urn:resomatcha:targetProfile");stateChanged=map("http://lv2plug.in/ns/ext/state#StateChanged");plotKey=map("urn:resomatcha:frequencyResponse");vectorType=map("http://lv2plug.in/ns/ext/atom#Vector");floatType=map("http://lv2plug.in/ns/ext/atom#Float");stringType=map("http://lv2plug.in/ns/ext/atom#String");sourceHashKey=map("urn:resomatcha:sourceSHA256");targetHashKey=map("urn:resomatcha:targetSHA256");}
 // Publish paths only after the corresponding IR has fully committed.
 void invalidateState() noexcept {committedPaths.invalidate();}
 void snapshot(){committedPaths.publish(activeRequest.source,activeRequest.target,activeSourceHash,activeTargetHash);}
 bool paths(Path&s,Path&t,resomatcha::ProfileDigest& sh,resomatcha::ProfileDigest& th){return committedPaths.read(s,t,sh,th);}
 bool pathsCommitted() const noexcept {return desired.source==activeRequest.source&&desired.target==activeRequest.target&&(!desired.sourcePin[0]||desired.sourcePin==activeSourceHash)&&(!desired.targetPin[0]||desired.targetPin==activeTargetHash);}
 void commit(){const bool changed=activeRequest.source!=nextRequest.source||activeRequest.target!=nextRequest.target||activeSourceHash!=nextSourceHash||activeTargetHash!=nextTargetHash;activeRequest=nextRequest;activeSourceHash=nextSourceHash;activeTargetHash=nextTargetHash;if(same(desired,activeRequest)&&!dirty){snapshot();state=2;if(changed)stateReport=true;}else if(pathsCommitted()){if(changed){snapshot();stateReport=true;}state=1;}else{invalidateState();state=1;}}
 static bool same(const Request&a,const Request&b){return a.source==b.source&&a.target==b.target&&a.sourcePin==b.sourcePin&&a.targetPin==b.targetPin&&a.ref==b.ref&&a.profileGain==b.profileGain&&a.autoTrim==b.autoTrim&&a.limit==b.limit&&a.morph==b.morph&&a.morphWeight==b.morphWeight&&a.reliable==b.reliable&&a.balanced==b.balanced&&a.regularized==b.regularized&&a.floorDb==b.floorDb;}
 void parse(){if(!control||control->type!=seq||control->size<8||control->size>65536)return;auto b=reinterpret_cast<const unsigned char*>(control)+16;auto end=reinterpret_cast<const unsigned char*>(control)+8+control->size;while(end-b>=16){Atom a;memcpy(&a,b+8,8);if(a.size>65536||size_t(end-b)<16+a.size)break;if((a.type==obj||a.type==blank)&&a.size>=8){uint32_t typ;memcpy(&typ,b+20,4);if(typ==get){uint32_t key=0;auto q=b+24;auto e=b+16+a.size;while(e-q>=16){uint32_t k;Atom pa;memcpy(&k,q,4);memcpy(&pa,q+8,8);if(pa.size>65536||size_t(e-q)<16+pa.size)break;if(k==prop&&pa.type==urid&&pa.size==4)memcpy(&key,q+16,4);if(size_t(e-q)<16+pad(pa.size))break;q+=16+pad(pa.size);}if(!key||key==plotKey)plotPending=true;if(!key||key==src||key==dst)report=true;}if(typ==set){uint32_t key=0;const char*v=nullptr;uint32_t len=0,valueType=0;bool hasVal=false;auto q=b+24;auto e=b+16+a.size;while(e-q>=16){uint32_t k;Atom pa;memcpy(&k,q,4);memcpy(&pa,q+8,8);if(pa.size>65536||size_t(e-q)<16+pa.size)break;if(k==prop&&pa.type==urid&&pa.size==4)memcpy(&key,q+16,4);if(k==val&&(pa.type==path||pa.type==stringType)&&pa.size<=P){v=reinterpret_cast<const char*>(q+16);len=pa.size;valueType=pa.type;hasVal=true;}if(size_t(e-q)<16+pad(pa.size))break;q+=16+pad(pa.size);}if(hasVal&&(key==src||key==dst)){size_t slen=0;if(extract_string(v,len,P-1,slen)&&(valueType==path||(valueType==stringType&&slen==0))){auto& p=key==src?desired.source:desired.target;Path x{};if(slen)memcpy(x.data(),v,slen);invalidateState();if(x!=p){p=x;report=true;}(key==src?desired.sourcePin:desired.targetPin)={};dirty=true;}}}}if(size_t(end-b)<16+pad(a.size))break;b+=16+pad(a.size);}}
 void emit(float mix,float gainValue,bool bypass){if(!notify)return;uint32_t capacity=notify->size;notify->type=seq;notify->size=0;if(capacity<8)return;notify->size=8;auto*b=reinterpret_cast<unsigned char*>(notify);memset(b+8,0,8);if(stateReport&&committedPaths.ready()){if(capacity-notify->size<24)return;auto q=b+8+notify->size;memset(q,0,24);uint32_t sz=8;memcpy(q+8,&sz,4);memcpy(q+12,&obj,4);memcpy(q+20,&stateChanged,4);notify->size+=24;stateReport=false;}if(plotPending&&(plotWait>=unsigned(rate*.25)||(!fade&&!resultReady&&!pending&&!dirty))){constexpr uint32_t len=8+sizeof(resomatcha::response::Plot),body=48+pad(len),event=16+pad(body);if(capacity-notify->size>=event){auto q=b+8+notify->size;memset(q,0,event);auto wr=[&](unsigned off,uint32_t v){memcpy(q+off,&v,4);};wr(8,body);wr(12,obj);wr(20,set);wr(24,prop);wr(32,4);wr(36,urid);wr(40,plotKey);wr(48,val);wr(56,len);wr(60,vectorType);wr(64,4);wr(68,floatType);auto p=resomatcha::response::plot(curves[active],bypass?0:bankMorph[active]?1:mix,bypass?1:gainValue);memcpy(q+72,p.data(),sizeof(p));notify->size+=event;plotPending=false;plotWait=0;}}if(!report)return;for(auto k:{src,dst}){auto&p=k==src?desired.source:desired.target;uint32_t len=strlen(p.data())+1,body=8+24+16+pad(len),event=16+pad(body);if(capacity-notify->size<event)return;auto q=b+8+notify->size;memset(q,0,event);auto wr=[&](unsigned off,uint32_t v){memcpy(q+off,&v,4);};wr(8,body);wr(12,obj);wr(20,set);wr(24,prop);wr(32,4);wr(36,urid);wr(40,k);wr(48,val);wr(56,len);wr(60,path);memcpy(q+64,p.data(),len);notify->size+=event;}report=false;}
 void run(unsigned n){
  parse();
  auto cv=[](const float*p,float d){return p&&std::isfinite(*p)?*p:d;};
  int ref=cv(algorithm,0)>=.5,pg=cv(gain_mode,0)>=.5;
  int trim=cv(safety,0)>=.5;
  float lim=std::clamp(cv(limit,12),3.f,24.f);
  int morph=cv(mixMode,0)>=.5f;
  float requestedWeight=std::clamp(cv(weight,100),0.f,100.f);
  int mw=morph?int(std::lround(requestedWeight)):100;
  if(morph!=desired.morph||mw!=desired.morphWeight){desired.morph=morph;desired.morphWeight=mw;dirty=true;}
  int reg=!ref&&cv(regularization,0)>=.5;
  float floorDb=reg?std::clamp(cv(regularizationFloor,-40),-60.f,-20.f):-40.f;
  if(reg!=desired.regularized||floorDb!=desired.floorDb){desired.regularized=reg;desired.floorDb=floorDb;dirty=true;}
  int bal=cv(balance,0)>=.5;
  if(bal!=desired.balanced){desired.balanced=bal;dirty=true;}
  int rel=cv(reliable,0)>=.5;
  if(rel!=desired.reliable){desired.reliable=rel;dirty=true;}
  if(ref!=desired.ref||pg!=desired.profileGain||lim!=desired.limit||trim!=desired.autoTrim){desired.ref=ref;desired.profileGain=pg;desired.limit=lim;desired.autoTrim=trim;dirty=true;}
  if(completed.exchange(false,std::memory_order_acquire)){pending=false;resultReady=true;}
  if(dirty&&!pathsCommitted())invalidateState();
  if(resultReady&&!fade){resultReady=false;if(resultOk&&same(desired,submitted)){std::swap(banks[1-active],result);curves[1-active]=resultCurve;bankMorph[1-active]=submitted.morph;nextMorphWeight=submitted.morphWeight;nextRequest=submitted;nextSourceHash=resultSourceHash;nextTargetHash=resultTargetHash;{resomatcha::rt::ScopedDenormals guard;engine.refresh(*banks[1-active],1-active);}fade=fadeLen;nextTrim=resultTrim;state=1;}else if(!resultOk&&same(desired,submitted))state=3;}
  if(dirty&&!pending&&!resultReady&&!fade){submitted=desired;dirty=false;pending=true;state=1;uint32_t ticket=1;if(scheduler->schedule_work(scheduler->handle,sizeof(ticket),&ticket)!=LV2_WORKER_SUCCESS){pending=false;dirty=true;state=3;}}
  bool on=cv(enabled,1)>=.5;
  float tw=on?requestedWeight*.01f:0;
  float tg=on?std::pow(10.f,std::clamp(cv(gain,0),-24.f,24.f)*.05f):1;
  float step=1.f/std::max(1.,rate*.005);
  {resomatcha::rt::ScopedDenormals denormals;for(unsigned i=0;i<n;i++){float x=in?in[i]:0;if(resomatcha::rt::invalid_input(x))x=0;x=resomatcha::rt::quiet_input(x);engine.push(x);wet+=(tw-wet)*step;engaged+=((on?1.f:0.f)-engaged)*step;g+=(tg-g)*step;auto contribution=[&](unsigned slot){return (bankMorph[slot]?engaged:wet)*(engine.sample(*banks[slot],slot)-x);};float y=contribution(active);if(fade){float a=1.f-float(fade)/fadeLen;y+=(contribution(1-active)-y)*a;if(!--fade){active=1-active;activeTrim=nextTrim;activeMorphWeight=nextMorphWeight;commit();plotPending=true;}}engine.advance(*banks[active],active,fade?banks[1-active]:nullptr);if(out)out[i]=resomatcha::rt::finite_output(g*(x+y));}}
  if(latency)*latency=0;
  if(status)*status=state;
  if(length)*length=banks[active]->n;
  if(trimOut)*trimOut=activeTrim;
  if(morphApplied)*morphApplied=bankMorph[active]?activeMorphWeight:-1;
  if(plotPending)plotWait+=std::min(n,unsigned(rate*.25)-std::min(plotWait,unsigned(rate*.25)));
  emit(requestedWeight*.01f,tg,!on);
 }
 // Worker only. Each instance has a fixed sample rate. Entries own their
 // coefficients, never a pointer into the rotating audio banks.
 struct Prepared {
  Request request{};
  resomatcha::ProfileDigest source{},target{};
  Bank bank{};
  resomatcha::response::Curve curve{};
  float trim=0;
  uint64_t used=0;
 };
 std::array<Prepared,4> recent{};
 uint64_t useClock=0;

 bool recall(){
  RESOMATCHA_WORKER_SCOPE(cache);
  if(!submitted.source[0] || !submitted.target[0]) return false;
  for(auto& item:recent){
   if(!item.used || !same(item.request,submitted)) continue;
   // The request includes both state pins. Only validated requests enter
   // the cache, and both files must still match their original digests.
   // A pin mismatch fails this job and evicts stale prepared state.
   auto current=[&](resomatcha::ProfileCache& cache,const Path& path,const resomatcha::ProfileDigest& pin){
    if(!pin[0])return cache.digest_for(path.data());
    bool ok=false;
    try{ok=cache.matches_pin(path.data(),pin);}catch(...){item.used=0;throw;}
    if(!ok){item.used=0;throw std::runtime_error("prepared profile changed");}
    return pin;
   };
   if(current(sourceCache,submitted.source,submitted.sourcePin)!=item.source ||
      current(targetCache,submitted.target,submitted.targetPin)!=item.target){
    item.used=0;
    return false;
   }
   *result=item.bank;
   resultCurve=item.curve;
   resultTrim=item.trim;
   resultSourceHash=item.source;
   resultTargetHash=item.target;
   item.used=++useClock;
   return true;
  }
  return false;
 }

 void remember() noexcept {
  auto* slot=&recent.front();
  for(auto& item:recent){
   if(item.used && same(item.request,submitted)){slot=&item;break;}
   if(item.used<slot->used) slot=&item;
  }
  slot->request=submitted;
  slot->source=resultSourceHash;
  slot->target=resultTargetHash;
  slot->bank=*result;
  slot->curve=resultCurve;
  slot->trim=resultTrim;
  slot->used=++useClock;
 }

 void compute(){
  resultOk=false;resultTrim=0;resultSourceHash={};resultTargetHash={};
  try{
   if(recall()){resultOk=true;return;}
   if(!submitted.source[0] || !submitted.target[0]){
    *result=Bank{};
    resultCurve=resomatcha::response::unity();
   }
   const resomatcha::Profile *s=nullptr,*t=nullptr;
   if(submitted.source[0])try{s=&sourceCache.get(submitted.source.data(),submitted.balanced&&!submitted.ref,submitted.sourcePin);resultSourceHash=sourceCache.digest();}catch(...){}
   if(submitted.target[0])try{t=&targetCache.get(submitted.target.data(),submitted.balanced&&!submitted.ref,submitted.targetPin);resultTargetHash=targetCache.digest();}catch(...){}
   if((submitted.source[0]&&!s)||(submitted.target[0]&&!t))throw std::runtime_error("invalid profile");
   if((submitted.sourcePin[0]&&submitted.sourcePin!=resultSourceHash)||(submitted.targetPin[0]&&submitted.targetPin!=resultTargetHash))throw std::runtime_error("profile digest mismatch");
   if(s&&t){RESOMATCHA_WORKER_SCOPE(ir);auto ir=resomatcha::generate(*s,*t,rate,submitted.ref,submitted.limit,submitted.profileGain,submitted.morph?submitted.morphWeight/100.:1.,submitted.reliable,submitted.regularized,submitted.floorDb);resultTrim=float(resomatcha::apply_gain_safety(ir,submitted.autoTrim?resomatcha::GainSafety::AutoTrim:resomatcha::GainSafety::Reject));result->prepare(ir.h.data(),ir.h.size(),engine.fft);resultCurve=resomatcha::response::measure(ir.h.data(),ir.h.size(),rate);}
   if(s && t) remember();
   resultOk=true;
  }catch(...){}
 }
};
LV2_Handle inst(const LV2_Descriptor*,double r,const char*,const LV2_Feature*const*f){auto*m=static_cast<const LV2_URID_Map*>(feature(f,"http://lv2plug.in/ns/ext/urid#map"));auto*w=static_cast<const LV2_Worker_Schedule*>(feature(f,"http://lv2plug.in/ns/ext/worker#schedule"));if(!m||!m->map||!w||!w->schedule_work||!std::isfinite(r)||r<44100||r>48000)return nullptr;try{return new Plugin(r,m,w);}catch(...){return nullptr;}}
void connect(LV2_Handle h,uint32_t i,void*v){
 auto&p=*static_cast<Plugin*>(h);auto*f=static_cast<float*>(v);
 switch(i){
  case 0:p.in=f;break;
  case 1:p.out=f;break;
  case 2:p.control=static_cast<Atom*>(v);break;
  case 3:p.notify=static_cast<Atom*>(v);break;
  case 4:p.enabled=f;break;
  case 5:p.weight=f;break;
  case 6:p.gain=f;break;
  case 7:p.mixMode=f;break;
  case 8:p.algorithm=f;break;
  case 9:p.gain_mode=f;break;
  case 10:p.limit=f;break;
  case 11:p.safety=f;break;
  case 12:p.regularization=f;break;
  case 13:p.regularizationFloor=f;break;
  case 14:p.reliable=f;break;
  case 15:p.balance=f;break;
  case 16:p.latency=f;break;
  case 17:p.status=f;break;
  case 18:p.length=f;break;
  case 19:p.trimOut=f;break;
  case 20:p.morphApplied=f;break;
 }
}
void activate(LV2_Handle h){auto&p=*static_cast<Plugin*>(h);p.engine.reset();if(p.fade){p.active=1-p.active;p.activeTrim=p.nextTrim;p.activeMorphWeight=p.nextMorphWeight;p.fade=0;p.commit();}p.wet=0;p.engaged=0;p.g=1;p.plotPending=true;}
void run(LV2_Handle h,uint32_t n){static_cast<Plugin*>(h)->run(n);}
void cleanup(LV2_Handle h){delete static_cast<Plugin*>(h);}
LV2_Worker_Status work(LV2_Handle h,LV2_Worker_Respond_Function respond,LV2_Worker_Respond_Handle rh,uint32_t size,const void*data){if(size!=4||!data)return LV2_WORKER_ERR_UNKNOWN;uint32_t ticket;memcpy(&ticket,data,4);if(ticket!=1)return LV2_WORKER_ERR_UNKNOWN;auto&p=*static_cast<Plugin*>(h);p.compute();p.completed.store(true,std::memory_order_release);uint32_t t=1;return respond(rh,4,&t);}
LV2_Worker_Status response(LV2_Handle h,uint32_t size,const void*){if(size!=4)return LV2_WORKER_ERR_UNKNOWN;(void)h;return LV2_WORKER_SUCCESS;}
void release(char*s,const LV2_Feature*const*f){auto*fp=static_cast<const LV2_State_Free_Path*>(feature(f,"http://lv2plug.in/ns/ext/state#freePath"));if(fp)fp->free_path(fp->handle,s);else std::free(s);}
LV2_State_Status save(LV2_Handle h,LV2_State_Store_Function store,LV2_State_Handle sh,uint32_t,const LV2_Feature*const*f){
 auto&p=*static_cast<Plugin*>(h);auto*map=static_cast<const LV2_State_Map_Path*>(feature(f,"http://lv2plug.in/ns/ext/state#mapPath"));Path s,t;resomatcha::ProfileDigest shash{},thash{};
 if(!p.paths(s,t,shash,thash))return LV2_STATE_ERR_UNKNOWN;
 try{if((s[0]&&resomatcha::profile_digest(s.data())!=shash)||(t[0]&&resomatcha::profile_digest(t.data())!=thash))return LV2_STATE_ERR_UNKNOWN;}catch(...){return LV2_STATE_ERR_UNKNOWN;}
 // Resolve both paths before calling the store callback: a mapping failure must not publish half a pair.
 char* mapped[2]{};const Path* selected[]={&s,&t};uint32_t keys[]={p.src,p.dst};
 for(unsigned i=0;i<2;++i){if(!(*selected[i])[0])continue;if(!map){for(auto* x:mapped)if(x)release(x,f);return LV2_STATE_ERR_NO_FEATURE;}mapped[i]=map->abstract_path(map->handle,selected[i]->data());if(!mapped[i]){for(auto* x:mapped)if(x)release(x,f);return LV2_STATE_ERR_UNKNOWN;}}
 LV2_State_Status status=LV2_STATE_SUCCESS;for(unsigned i=0;i<2&&status==LV2_STATE_SUCCESS;++i)if(mapped[i])status=store(sh,keys[i],mapped[i],strlen(mapped[i])+1,p.path,3);
 if(status==LV2_STATE_SUCCESS&&s[0])status=store(sh,p.sourceHashKey,shash.data(),shash.size(),p.stringType,3);
 if(status==LV2_STATE_SUCCESS&&t[0])status=store(sh,p.targetHashKey,thash.data(),thash.size(),p.stringType,3);
 for(auto* x:mapped)if(x)release(x,f);
 return status;
}
LV2_State_Status restore(LV2_Handle h,LV2_State_Retrieve_Function retrieve,LV2_State_Handle sh,uint32_t,const LV2_Feature*const*f){
 auto&p=*static_cast<Plugin*>(h);auto*map=static_cast<const LV2_State_Map_Path*>(feature(f,"http://lv2plug.in/ns/ext/state#mapPath"));
 Request r=p.desired;r.sourcePin={};r.targetPin={};
 for(auto k:{p.src,p.dst}){
  auto&v=k==p.src?r.source:r.target;v.fill(0);size_t n=0;uint32_t type=0,flags=0;
  auto*x=static_cast<const char*>(retrieve(sh,k,&n,&type,&flags));if(!x)continue;
  size_t slen=0;if(!extract_string(x,n,P-1,slen))return LV2_STATE_ERR_BAD_TYPE;
  if(slen==0){if(type!=p.path&&type!=p.stringType)return LV2_STATE_ERR_BAD_TYPE;continue;}
  if(type!=p.path)return LV2_STATE_ERR_BAD_TYPE;
  if(!map)return LV2_STATE_ERR_NO_FEATURE;
  Path rel{};memcpy(rel.data(),x,slen);
  char*a=map->absolute_path(map->handle,rel.data());if(!a)return LV2_STATE_ERR_UNKNOWN;
  if(strlen(a)>=P){release(a,f);return LV2_STATE_ERR_NO_SPACE;}
  strcpy(v.data(),a);release(a,f);
 }
 for(auto k:{p.sourceHashKey,p.targetHashKey}){
  auto& pin=k==p.sourceHashKey?r.sourcePin:r.targetPin;auto& v=k==p.sourceHashKey?r.source:r.target;
  size_t n=0;uint32_t type=0,flags=0;
  auto* x=static_cast<const char*>(retrieve(sh,k,&n,&type,&flags));if(!x)continue;
  size_t slen=0;if(type!=p.stringType||!extract_string(x,n,64,slen))return LV2_STATE_ERR_BAD_TYPE;
  if(slen==0&&!v[0])continue;
  if(slen!=64||!v[0])return LV2_STATE_ERR_BAD_TYPE;
  memcpy(pin.data(),x,64);pin[64]='\0';
  if(!resomatcha::valid_digest(pin))return LV2_STATE_ERR_BAD_TYPE;
  try{if(resomatcha::profile_digest(v.data())!=pin)return LV2_STATE_ERR_UNKNOWN;}catch(...){return LV2_STATE_ERR_UNKNOWN;}
 }
 p.invalidateState();p.desired=r;p.dirty=true;p.report=true;return LV2_STATE_SUCCESS;
}
const LV2_Worker_Interface wi={work,response,nullptr};const LV2_State_Interface si={save,restore};const void*ext(const char*u){if(!strcmp(u,"http://lv2plug.in/ns/ext/worker#interface"))return &wi;if(!strcmp(u,"http://lv2plug.in/ns/ext/state#interface"))return &si;return nullptr;}
const LV2_Descriptor descriptor={uri,inst,connect,activate,run,nullptr,cleanup,ext};
}
extern "C" __attribute__((visibility("default"))) const LV2_Descriptor* lv2_descriptor(uint32_t i){return i==0?&descriptor:nullptr;}
