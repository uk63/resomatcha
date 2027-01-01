#include "capture.hpp"
#include <cassert>
#include <cmath>
#include <complex>
#include <iostream>
#include <stdexcept>
#include <vector>

namespace {
constexpr double pi=3.14159265358979323846;
constexpr unsigned fs=48000;
double actual(double f){return 1/std::sqrt(1+std::pow(f/1700,4));}
std::vector<float> signal(bool target){
    std::vector<float> x(fs*25);
    for(unsigned i=0;i<12;++i){
        double f=82.406889*std::pow(2.,i/12.);
        for(unsigned j=0;j<fs;++j){
            double t=double(j)/fs,y=0;
            for(unsigned k=1;k<=32;++k)
                y+=(target?actual(f*k):1.)*std::sin(2*pi*f*k*t)/std::pow(k,1.3);
            x[i*2*fs+fs/2+j]=.15*y*std::exp(-3*t)*std::min(t/.005,1.);
        }
    }
    return x;
}
double response(const resomatcha::IR& ir,double f,double rate){
    auto w=std::polar(1.,-2*pi*f/rate);std::complex<double> z=0;
    for(auto i=ir.h.rbegin();i!=ir.h.rend();++i)z=z*w+double(*i);
    return 20*std::log10(std::max(1e-15,std::abs(z)));
}
double l1(const resomatcha::IR& ir){double s=0;for(float x:ir.h)s+=std::abs(double(x));return s;}
}
int main(){
    for(double rate:{44100.,48000.})for(int end:{1000,1977})for(bool reg:{false,true}){
        resomatcha::Profile s{.1,resomatcha::Vec(end-82,1)},t{.1,resomatcha::Vec(end-82,2)};
        auto ir=resomatcha::generate(s,t,rate,false,12,false,1,false,reg);
        double pass=response(ir,500,rate),stop=response(ir,3000,rate);
        std::cout<<rate<<" end="<<end<<" regularized="<<reg<<" 500Hz="<<pass<<" 3000Hz="<<stop<<'\n';
        assert(std::abs(pass-20*std::log10(2.))<.2);assert(std::abs(stop)<.1);
        auto half=resomatcha::generate(s,t,rate,false,12,false,.5,false,reg);
        assert(std::abs(response(half,500,rate)-pass*.5)<.1);
    }
    for(double rate:{44100.,48000.})for(bool reverse:{false,true})for(double morph:{.5,1.}){
        resomatcha::Profile a{.1,resomatcha::Vec(3918,1)},b{.1,resomatcha::Vec(3001,2)};b.start=1000;
        auto ir=resomatcha::generate(reverse?b:a,reverse?a:b,rate,false,12,false,morph);
        for(double f:{100.,500.,800.,5000.})assert(std::abs(response(ir,f,rate))<.15);
        double pass=response(ir,2000,rate),want=(reverse?-1:1)*morph*20*std::log10(2.);
        std::cout<<"arbitrary axis "<<rate<<" reverse="<<reverse<<" morph="<<morph<<" 500Hz="<<response(ir,500,rate)<<" 2kHz="<<pass<<'\n';
        assert(std::abs(pass-want)<.2);
    }
    resomatcha::Profile s{.1,resomatcha::Vec(9918,1)},t=s;t.mag.back()=1.001;
    bool rejected=false;try{resomatcha::generate(s,t,fs,true,12,false);}catch(const std::runtime_error& e){rejected=std::string(e.what()).find("XT-length")!=std::string::npos;}assert(rejected);
    for(int bins:{23916,23917,23918}){s.mag.assign(bins,1);t=s;assert(resomatcha::generate(s,t,fs,true,12,false).h.size()==8192);}
    s.mag.assign(23918,1);t=s;t.volume=.4;t.mag.assign(23918,4);
    auto unsafe=resomatcha::generate(s,t,fs,false,12,true,1,false,true);assert(l1(unsafe)>32);
    auto raw=unsafe;assert(resomatcha::apply_gain_safety(raw,resomatcha::GainSafety::Raw)==0&&raw.h==unsafe.h);
    rejected=false;try{resomatcha::apply_gain_safety(unsafe,resomatcha::GainSafety::Reject);}catch(const std::runtime_error&){rejected=true;}assert(rejected&&raw.h==unsafe.h);
    double trim=resomatcha::apply_gain_safety(unsafe,resomatcha::GainSafety::AutoTrim);assert(trim<0&&l1(unsafe)<=32&&l1(unsafe)>31.98);
    std::cout<<"unsafe L1="<<l1(raw)<<" trimmed L1="<<l1(unsafe)<<" trim dB="<<trim<<'\n';
    auto x=signal(false),y=signal(true);
    for(double evidence:{0.,18.}){
        auto a=resomatcha::capture(x.data(),x.size(),fs,evidence),b=resomatcha::capture(y.data(),y.size(),fs,evidence);
        assert(a.error==resomatcha::CaptureOK&&b.error==resomatcha::CaptureOK&&a.notes==12&&b.notes==12);
        for(bool reg:{false,true}){
            auto ir=resomatcha::generate(a.profile,b.profile,fs,false,12,false,1,false,reg);
            for(double f:{500.,1000.,1500.,2000.,2500.,3000.}){
                double want=20*std::log10(actual(f)),got=response(ir,f,fs);
                std::cout<<"capture evidence="<<evidence<<" regularized="<<reg<<" Hz="<<f<<" expected="<<want<<" actual="<<got<<'\n';
                assert(std::abs(got-want)<.5);
            }
        }
    }
    std::cout<<"DSP correctness PASS\n";
}
