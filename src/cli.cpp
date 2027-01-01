#include "dsp_cli.hpp"
#include "core.hpp"
#include "atomic_output.hpp"
#include <charconv>
#include <cmath>
#include <sstream>
#include <fstream>
#include <iostream>
#include <cstdint>
#include <string_view>
namespace {
void u32(std::ostream&o,uint32_t v){for(int i=0;i<4;i++)o.put(char(v>>(i*8)));}
void u16(std::ostream&o,uint16_t v){o.put(char(v));o.put(char(v>>8));}
int parse_int_arg(std::string_view s,const char* name){
 if(s.empty())throw std::runtime_error(std::string("invalid ")+name);
 int v=0;
 const char* begin=s.data();
 const char* end=begin+s.size();
 if(*begin=='+'){++begin;if(begin==end||*begin=='-'||*begin=='+')throw std::runtime_error(std::string("invalid ")+name);}
 auto r=std::from_chars(begin,end,v,10);
 if(r.ec!=std::errc{}||r.ptr!=end)throw std::runtime_error(std::string("invalid ")+name);
 return v;
}
double parse_double_arg(std::string_view s,const char* name){
 if(s.empty())throw std::runtime_error(std::string("invalid ")+name);
 double v=0;
 const char* begin=s.data();
 const char* end=begin+s.size();
 if(*begin=='+'){++begin;if(begin==end||*begin=='-'||*begin=='+')throw std::runtime_error(std::string("invalid ")+name);}
 auto r=std::from_chars(begin,end,v,std::chars_format::general);
 if(r.ec!=std::errc{}||r.ptr!=end||!std::isfinite(v))throw std::runtime_error(std::string("invalid ")+name);
 return v;
}
constexpr const char* kIrUsage="usage: resomatcha-dsp ir source target output.wav [reference|enhanced|regularized] [rate] [profileGain 0|1] [morph 0..1] [confidence 0|1] [equal_positions 0|1] [regularization_floor_db -60..-20] [reject|trim|raw] [max_correction_db 3..24]\n";
}
namespace resomatcha::cli {
int run_ir(int argc,char**argv){try{if(argc==2&&(std::string_view(argv[1])=="--help"||std::string_view(argv[1])=="-h")){std::cout<<kIrUsage;return 0;}if(argc<4||argc>13){std::cerr<<kIrUsage;return 2;}std::string mode=argc>4?argv[4]:"enhanced";if(mode!="reference"&&mode!="enhanced"&&mode!="regularized")throw std::runtime_error("unknown algorithm");bool ref=mode=="reference";int rate=argc>5?parse_int_arg(argv[5],"rate"):48000;bool gain=argc>6?parse_int_arg(argv[6],"profileGain")!=0:false;double morph=argc>7?parse_double_arg(argv[7],"morph"):1.0;bool reliable=argc>8?parse_int_arg(argv[8],"confidence")!=0:false;bool equalPos=argc>9?parse_int_arg(argv[9],"equal_positions")!=0:false;double floorDb=argc>10?parse_double_arg(argv[10],"regularization_floor_db"):-40.0;double maxCorr=argc>12?parse_double_arg(argv[12],"max_correction_db"):12.0;if(!(maxCorr>=3.0&&maxCorr<=24.0))throw std::runtime_error("max_correction_db must be in 3..24");auto load=[&](const char* path){auto p=resomatcha::load(path);if(!ref&&equalPos&&p.positioned){auto balanced=resomatcha::aggregate_balanced(resomatcha::load_guided(path));balanced.metadata=p.metadata;return balanced;}return p;};auto ir=resomatcha::generate(load(argv[1]),load(argv[2]),rate,ref,maxCorr,gain,morph,reliable,mode=="regularized",floorDb);std::string safety=argc>11?argv[11]:"reject";if(safety!="reject"&&safety!="trim"&&safety!="raw")throw std::runtime_error("unknown safety policy");double trim=resomatcha::apply_gain_safety(ir,safety=="raw"?resomatcha::GainSafety::Raw:safety=="trim"?resomatcha::GainSafety::AutoTrim:resomatcha::GainSafety::Reject);std::ostringstream o(std::ios::binary|std::ios::out);uint32_t bytes=ir.h.size()*4;o.write("RIFF",4);u32(o,36+bytes);o.write("WAVEfmt ",8);u32(o,16);u16(o,3);u16(o,1);u32(o,rate);u32(o,rate*4);u16(o,4);u16(o,32);o.write("data",4);u32(o,bytes);o.write(reinterpret_cast<char*>(ir.h.data()),bytes);if(!o)throw std::runtime_error("write failed");resomatcha::write_new_file(argv[3],o.str());std::cout<<"taps="<<ir.h.size()<<" junction="<<ir.junction<<" max truncation error="<<ir.error<<" dB; safety trim="<<trim<<" dB\n";return 0;}catch(const std::exception&e){std::cerr<<e.what()<<'\n';return 1;}}
}
