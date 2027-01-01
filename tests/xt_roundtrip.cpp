#include "core.hpp"
#include <iostream>
#include <filesystem>
#include <fstream>
#include <string>
#include <vector>
#include <cmath>
#include <stdexcept>
struct Pair{resomatcha::Profile original,converted;};
int main(int argc,char**argv){try{if(argc!=2)return 2;std::ifstream f(argv[1]);std::vector<Pair>s,t;std::string role,a,b;while(std::getline(f,role)&&std::getline(f,a)&&std::getline(f,b)){auto p=resomatcha::load(a),q=resomatcha::load(b);if(p.volume!=q.volume||p.start!=q.start||p.step!=q.step||p.mag!=q.mag)throw std::runtime_error("profile changed: "+a);(role=="Source"?s:t).push_back({std::move(p),std::move(q)});}if(s.empty()||t.empty())return 2;unsigned count=0,over[4]={},trimFailures=0;double maxL1=0;for(auto& x:s)for(auto& y:t)for(bool ref:{false,true})for(bool gain:{false,true}){auto h=resomatcha::generate(x.original,y.original,48000,ref,12,gain),k=resomatcha::generate(x.converted,y.converted,48000,ref,12,gain);if(h.h!=k.h||h.junction!=k.junction||h.error!=k.error)throw std::runtime_error("IR changed");double l1=0;for(auto v:h.h)l1+=std::abs(v);maxL1=std::max(maxL1,l1);if(l1>32){over[2*ref+gain]++;double check=0;for(auto v:h.h)check+=std::abs(float(v*(31.99/l1)));if(check>32)trimFailures++;}++count;}unsigned regCount[2]{},regReject[2]{},regLong[2]{};double regMax[2]{};
 for(auto& x:s)for(auto& y:t)for(bool gain:{false,true}){auto h=resomatcha::generate(x.original,y.original,48000,false,12,gain,1,false,true),k=resomatcha::generate(x.converted,y.converted,48000,false,12,gain,1,false,true);if(h.h!=k.h)throw std::runtime_error("regularized IR changed");double l1=0;for(auto v:h.h){if(!std::isfinite(v))throw std::runtime_error("nonfinite regularized IR");l1+=std::abs(v);}++regCount[gain];regReject[gain]+=l1>32;regLong[gain]+=h.h.size()==8192;regMax[gain]=std::max(regMax[gain],l1);if(l1>32){double check=0;for(auto v:h.h)check+=std::abs(float(v*(31.99/l1)));if(check>32)++trimFailures;}}
 for(unsigned i=0;i<2;++i)std::cout<<"Regularized gain "<<i<<": "<<regCount[i]<<" identical, reject="<<regReject[i]<<", max L1="<<regMax[i]<<", full length="<<regLong[i]<<'\n';
 std::cout<<s.size()<<" source, "<<t.size()<<" target; "<<count<<" identical IR comparisons\nReject counts (enhanced off/on, reference off/on): "<<over[0]<<' '<<over[1]<<' '<<over[2]<<' '<<over[3]<<"\nMax L1: "<<maxL1<<"; trim bound failures: "<<trimFailures<<'\n';return trimFailures?1:0;}catch(const std::exception&e){std::cerr<<e.what()<<'\n';return 1;}}
