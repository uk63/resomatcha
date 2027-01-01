#include "dsp_cli.hpp"
#include "capture.hpp"
#include "wav_input.hpp"
#include <algorithm>
#include <charconv>
#include <cmath>
#include <iostream>
#include <stdexcept>
#include <string_view>
namespace {
unsigned integer(std::string_view s){unsigned v=0;auto r=std::from_chars(s.data(),s.data()+s.size(),v);if(r.ec!=std::errc{}||r.ptr!=s.data()+s.size())throw std::runtime_error("invalid integer");return v;}
double number(std::string_view s){double v=0;auto r=std::from_chars(s.data(),s.data()+s.size(),v);if(r.ec!=std::errc{}||r.ptr!=s.data()+s.size()||!std::isfinite(v))throw std::runtime_error("invalid number");return v;}
void usage(std::ostream& out){out<<"resomatcha-dsp capture classic|guided OUTPUT [--instrument ID] [--pickup ID] [--noise DB] [--reference] [--channel N] WAV...\nresomatcha-dsp capture check-note [--instrument ID] --position P [--noise DB] [--channel N] WAV\nClassic: one WAV, 2-80 seconds. Guided: one 2-3 second WAV per position in low-to-high string order.\n";for(unsigned i=0;i<resomatcha::instruments.size();++i)out<<i<<" "<<resomatcha::instruments[i].label<<" ("<<resomatcha::instruments[i].count()<<" positions)\n";}
void ensure(const resomatcha::CaptureResult& r,size_t position=0){if(r.error!=resomatcha::CaptureOK)throw std::runtime_error("capture error "+std::to_string(r.error)+(position?" at position "+std::to_string(position):""));}
}
namespace resomatcha::cli {
int run_capture(int argc,char** argv){try{
 if(argc==2&&(std::string_view(argv[1])=="--help"||std::string_view(argv[1])=="-h")){usage(std::cout);return 0;}
 if(argc<3){usage(std::cerr);return 2;}
 std::string_view mode=argv[1];
 if(mode=="check-note"){
  unsigned instrument=0,position=0,channel=0;double noise=0;std::vector<std::string> files;bool end=false;
  for(int i=2;i<argc;++i){
   std::string_view a=argv[i];
   if(!end&&a=="--"){end=true;continue;}
   if(!end&&a.starts_with("--")){
    if(i+1==argc)throw std::runtime_error("missing option value");
    std::string_view v=argv[++i];
    if(a=="--instrument")instrument=integer(v);
    else if(a=="--position")position=integer(v);
    else if(a=="--channel"){channel=integer(v);if(!channel)throw std::runtime_error("channel must be positive");}
    else if(a=="--noise")noise=number(v);
    else throw std::runtime_error("unknown option");
   }else files.emplace_back(a);
  }
  if(instrument>=resomatcha::instruments.size()||(noise!=0&&(noise<18||noise>36))||files.size()!=1)throw std::runtime_error("invalid check-note settings");
  const auto& spec=resomatcha::instruments[instrument];
  if(position<1||position>spec.count())throw std::runtime_error("position out of range");
  auto wav=resomatcha::read_capture_wav(files[0],channel,3);
  int expected=spec.midi(position-1);
  auto r=resomatcha::capture_note(wav.samples.data(),wav.samples.size(),wav.rate,expected,noise,instrument);
  double peakDb=r.peak>1e-12?20.0*std::log10(r.peak):-120.0;
  double bandEnd=r.profile.mag.empty()?0.0:r.profile.start+r.profile.step*(r.profile.mag.size()-1);
  std::cout<<"{\"ok\":"<<(r.error==resomatcha::CaptureOK?"true":"false")
           <<",\"error\":"<<r.error
           <<",\"position\":"<<position
           <<",\"expected_midi\":"<<expected
           <<",\"detected_midi\":"<<r.midi
           <<",\"peak\":"<<r.peak
           <<",\"peak_db\":"<<peakDb
           <<",\"noise_db\":"<<r.noiseDb
           <<",\"snr_db\":"<<r.snrDb
           <<",\"noise_status\":"<<r.noiseStatus
           <<",\"valid_notes\":"<<r.notes
           <<",\"quality\":"<<r.quality
           <<",\"band_end\":"<<bandEnd
           <<",\"sample_rate\":"<<wav.rate<<"}\n";
  return 0;
 }
 if(argc<4){usage(std::cerr);return 2;}
 if(mode!="classic"&&mode!="guided")throw std::runtime_error("unknown mode");
 bool guided=mode=="guided",reference=false;unsigned instrument=0,pickup=0,channel=0;double noise=0;std::vector<std::string> files;bool end=false;
 for(int i=3;i<argc;++i){std::string_view a=argv[i];if(!end&&a=="--"){end=true;continue;}if(!end&&a=="--reference"){reference=true;continue;}if(!end&&a.starts_with("--")){if(i+1==argc)throw std::runtime_error("missing option value");std::string_view v=argv[++i];if(a=="--instrument")instrument=integer(v);else if(a=="--pickup")pickup=integer(v);else if(a=="--channel"){channel=integer(v);if(!channel)throw std::runtime_error("channel must be positive");}else if(a=="--noise")noise=number(v);else throw std::runtime_error("unknown option");}else files.emplace_back(a);}
 if(instrument>=resomatcha::instruments.size()||pickup>5||(noise!=0&&(noise<18||noise>36))||(reference&&(guided||instrument||noise)))throw std::runtime_error("invalid capture settings");
 const auto& spec=resomatcha::instruments[instrument];
 if(files.size()!=(guided?spec.count():1))throw std::runtime_error("incorrect WAV count");
 resomatcha::CaptureResult result;resomatcha::GuidedProfiles positions;unsigned rate=0;
 if(guided){std::array<resomatcha::CaptureResult,resomatcha::maxPositions> notes;for(unsigned i=0;i<files.size();++i){auto wav=resomatcha::read_capture_wav(files[i],channel,3);if(rate&&rate!=wav.rate)throw std::runtime_error("mixed guided sample rates");rate=wav.rate;notes[i]=resomatcha::capture_note(wav.samples.data(),wav.samples.size(),rate,spec.midi(i),noise,instrument);ensure(notes[i],i+1);if(!instrument)positions[i]=notes[i].profile;}result=resomatcha::combine_instrument_notes(notes.data(),files.size(),instrument);ensure(result);if(!instrument)result.profile=resomatcha::aggregate_guided(positions);}
 else{auto wav=resomatcha::read_capture_wav(files[0],channel,80);rate=wav.rate;result=reference?resomatcha::capture_reference(wav.samples.data(),wav.samples.size(),rate):resomatcha::capture(wav.samples.data(),wav.samples.size(),rate,noise,instrument);ensure(result);}
 result.profile.metadata={reference?2u:1u,instrument,pickup,double(rate),noise};resomatcha::save_capture_file(result.profile,argv[2],guided&&!instrument?&positions:nullptr);
 std::cout<<"{\"valid_notes\":"<<result.notes<<",\"unique_midi_notes\":"<<result.unique<<",\"quality\":"<<result.quality<<",\"band_end\":"<<result.profile.start+result.profile.step*(result.profile.mag.size()-1)<<"}\n";return 0;
 }catch(const std::exception& e){std::cerr<<"resomatcha-dsp capture: "<<e.what()<<'\n';return 1;}}
}
