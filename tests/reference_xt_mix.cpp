#include "capture.hpp"
#include <algorithm>
#include <cmath>
#include <fstream>
#include <iostream>
#include <stdexcept>
#include <string>
int main(int argc,char**argv){try{
 if(argc!=2)return 2;
 constexpr unsigned fs=48000;constexpr double pi=3.14159265358979323846;
 std::vector<float> x(25*fs);
 for(unsigned i=0;i<12;++i){double f=82.406889*std::pow(2.,i/12.);for(unsigned j=0;j<fs;++j){double t=double(j)/fs,y=0;for(unsigned h=1;h<=19;++h)y+=std::sin(2*pi*f*h*t)/std::pow(h,1.3);x[i*2*fs+fs/2+j]=.15*y*std::exp(-3*t)*std::min(t/.005,1.);}}
 auto capture=resomatcha::capture_reference(x.data(),x.size(),fs);if(capture.error!=resomatcha::CaptureOK||capture.notes!=12)throw std::runtime_error("synthetic reference capture failed");
 std::ifstream in(argv[1]);std::string role,original,converted;unsigned count[6]{},reject[6]{},trimFailures=0;double maxL1[6]{};
 while(std::getline(in,role)&&std::getline(in,original)&&std::getline(in,converted)){
  if(role!="Source"&&role!="Target")throw std::runtime_error("unknown role");auto legacy=resomatcha::load(original);
  const auto& s=role=="Source"?legacy:capture.profile;const auto& t=role=="Source"?capture.profile:legacy;
  for(unsigned mode=0;mode<3;++mode)for(bool gain:{false,true}){unsigned m=2*mode+gain;auto ir=resomatcha::generate(s,t,fs,mode==1,12,gain,1,false,mode==2);double l1=0;for(auto v:ir.h){if(!std::isfinite(v))throw std::runtime_error("nonfinite IR");l1+=std::abs(v);}maxL1[m]=std::max(maxL1[m],l1);++count[m];if(l1>32){++reject[m];double check=0;for(auto v:ir.h)check+=std::abs(float(v*(31.99/l1)));if(check>32)++trimFailures;}}
 }
 for(unsigned m=0;m<6;++m)std::cout<<"mode "<<m<<" generated="<<count[m]<<" reject="<<reject[m]<<" max L1="<<maxL1[m]<<'\n';
 std::cout<<"mixed XT/reference synthetic trim failures="<<trimFailures<<'\n';return count[0]&&!trimFailures?0:1;
 }catch(const std::exception& e){std::cerr<<e.what()<<'\n';return 1;}}
