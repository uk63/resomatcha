// Actual LV2 run() timing, with prepared worker jobs executed outside the measured callback.
#include "lv2_api.hpp"
#include "rt_timing.hpp"
#include <array>
#include <cstdint>
#include <cstdlib>
#include <cstring>
#include <dlfcn.h>
#include <filesystem>
#include <fstream>
#include <map>
#include <string>
using namespace resomatcha::timing;
static void require(bool ok,const char* why){if(!ok)throw std::runtime_error(why);}
struct Temp {std::filesystem::path path;Temp(){char t[]="/tmp/resomatcha-rt-XXXXXX";auto p=mkdtemp(t);require(p,"mkdtemp");path=p;}~Temp(){std::error_code e;std::filesystem::remove_all(path,e);}};
struct Host {
 std::map<std::string,uint32_t> ids;uint32_t job=0,reply=0;LV2_Handle instance=nullptr;const LV2_Worker_Interface* worker=nullptr;
 static uint32_t map(void* h,const char* s){auto& m=static_cast<Host*>(h)->ids;auto i=m.find(s);if(i!=m.end())return i->second;auto k=uint32_t(m.size()+1);m.emplace(s,k);return k;}
 static LV2_Worker_Status schedule(void* h,uint32_t n,const void* p){auto& x=*static_cast<Host*>(h);if(n!=4||x.job)return LV2_WORKER_ERR_NO_SPACE;memcpy(&x.job,p,4);return LV2_WORKER_SUCCESS;}
 static LV2_Worker_Status respond(void* h,uint32_t n,const void* p){auto& x=*static_cast<Host*>(h);if(n!=4||x.reply)return LV2_WORKER_ERR_NO_SPACE;memcpy(&x.reply,p,4);return LV2_WORKER_SUCCESS;}
 void finish(){require(job!=0,"missing job");uint32_t j=job;job=0;require(worker->work(instance,respond,this,4,&j)==LV2_WORKER_SUCCESS,"worker");require(reply!=0,"missing response");require(worker->work_response(instance,4,&reply)==LV2_WORKER_SUCCESS,"response");reply=0;}
};
int main(int argc,char**argv){try{
 require(argc==2||argc==3,"usage: resomatcha-qualification-host plugin.so [switches 4..1000]");unsigned reps=24;if(argc==3){size_t end=0;auto n=std::stoul(argv[2],&end);require(end==strlen(argv[2])&&n>=4&&n<=1000,"switch count");reps=unsigned(n);}
 void* lib=dlopen(argv[1],RTLD_NOW);if(!lib)throw std::runtime_error(dlerror());auto entry=reinterpret_cast<const LV2_Descriptor*(*)(uint32_t)>(dlsym(lib,"lv2_descriptor"));require(entry,"descriptor");auto desc=entry(0);require(desc,"plugin descriptor");Temp temp;auto s=(temp.path/"source.gtprofile").string(),t=(temp.path/"target.gtprofile").string();for(auto& path:{s,t}){std::ofstream o(path);o<<"GTP1 83 1 0.1\n";for(int i=83;i<=24000;++i)o<<(path==s?1:2)<<'\n';require(bool(o),"write profile");}
 // Reference is deliberately 48 kHz only and always 8192 taps. Use Enhanced
 // at 44.1 kHz only if testing that algorithm separately, not as a fake long IR.
 std::cout<<"rate,frames,taps,phase,budget_us,"<<fields<<",checksum\n"<<std::setprecision(10);
 const bool logWorker = std::getenv("RESOMATCHA_WORKER_TIMING") != nullptr;
 if(logWorker) std::cerr<<"frames,switch,wall_us,cpu_us\n"<<std::setprecision(10);
 for(unsigned frames:{32u,64u,128u}){
  constexpr unsigned rate=48000;Host host;LV2_URID_Map map{&host,Host::map};LV2_Worker_Schedule schedule{&host,Host::schedule};LV2_Feature m{"http://lv2plug.in/ns/ext/urid#map",&map},w{"http://lv2plug.in/ns/ext/worker#schedule",&schedule};const LV2_Feature* features[]={&m,&w,nullptr};host.instance=desc->instantiate(desc,rate,".",features);require(host.instance,"instantiate");host.worker=static_cast<const LV2_Worker_Interface*>(desc->extension_data("http://lv2plug.in/ns/ext/worker#interface"));require(host.worker,"worker interface");
  std::array<float,128> in{},out{};in.fill(.1f);float ports[]={1,100,0,1,0,12,0,0,0};alignas(8) std::array<unsigned char,4096> control{},notify{};
  auto id=[&](const char* k){return Host::map(&host,k);};auto put=[](auto& b,unsigned off,uint32_t v){memcpy(b.data()+off,&v,4);};
  const auto seq=id("http://lv2plug.in/ns/ext/atom#Sequence");auto empty=[&]{put(control,0,8);put(control,4,seq);};
  auto send=[&](const char* key,const std::string& path){control.fill(0);unsigned off=16;uint32_t len=path.size()+1,body=48+((len+7)&~7u);put(control,0,8+16+body);put(control,4,seq);put(control,off+8,body);put(control,off+12,id("http://lv2plug.in/ns/ext/atom#Object"));put(control,off+20,id("http://lv2plug.in/ns/ext/patch#Set"));put(control,off+24,id("http://lv2plug.in/ns/ext/patch#property"));put(control,off+32,4);put(control,off+36,id("http://lv2plug.in/ns/ext/atom#URID"));put(control,off+40,id(key));put(control,off+48,id("http://lv2plug.in/ns/ext/patch#value"));put(control,off+56,len);put(control,off+60,id("http://lv2plug.in/ns/ext/atom#Path"));memcpy(control.data()+off+64,path.c_str(),len);};
  desc->connect_port(host.instance,0,in.data());desc->connect_port(host.instance,1,out.data());desc->connect_port(host.instance,2,control.data());desc->connect_port(host.instance,3,notify.data());desc->connect_port(host.instance,4,&ports[0]);desc->connect_port(host.instance,5,&ports[1]);desc->connect_port(host.instance,6,&ports[2]);desc->connect_port(host.instance,8,&ports[3]);desc->connect_port(host.instance,9,&ports[4]);desc->connect_port(host.instance,10,&ports[5]);desc->connect_port(host.instance,16,&ports[6]);desc->connect_port(host.instance,17,&ports[7]);desc->connect_port(host.instance,18,&ports[8]);desc->activate(host.instance);empty();
  double checksum=0,budget=1e6*frames/rate;Stats adoption,fade,steady,request;
  auto run=[&](Stats* group=nullptr){put(notify,0,4088);if(group)group->add(measure([&]{desc->run(host.instance,frames);}),budget);else desc->run(host.instance,frames);empty();for(unsigned i=0;i<frames;++i){require(std::isfinite(out[i]),"nonfinite host output");checksum+=out[i];}};
  auto settle=[&]{for(unsigned k=0;k<400&&ports[7]!=2;++k)run();require(ports[7]==2,"settle failed");};
  send("urn:resomatcha:sourceProfile",s);run();host.finish();settle();send("urn:resomatcha:targetProfile",s);run();host.finish();settle();require(ports[8]==8192,"long IR required");for(unsigned k=0;k<300;++k)run();
  for(unsigned rep=0;rep<reps;++rep){bool two=rep%2==0;send("urn:resomatcha:targetProfile",two?t:s);run(&request);
   if(logWorker){
     const auto job=measure([&]{host.finish();});
     std::cerr<<frames<<','<<rep+1<<','<<job.wall<<','<<job.cpu<<'\n';
   }else host.finish();
   run(&adoption);for(unsigned k=0;k<400&&ports[7]==1;++k)run(&fade);require(ports[7]==2&&ports[8]==8192,"switch failed");for(unsigned k=0;k<300+rep%4;++k)run(&steady);require(std::abs(out[frames-1]-(two?.2f:.1f))<.002f,"wrong committed IR");}
  for(auto item:{std::pair{"request",&request},std::pair{"adoption",&adoption},std::pair{"fade",&fade},std::pair{"steady",&steady}}){std::cout<<rate<<','<<frames<<",8192,"<<item.first<<','<<budget<<',';item.second->print();std::cout<<','<<checksum<<'\n';}
  desc->cleanup(host.instance);
 }
 dlclose(lib);return 0;
 }catch(const std::exception& e){std::cerr<<e.what()<<'\n';return 1;}}
