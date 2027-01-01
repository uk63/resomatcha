#pragma once
#if __has_include(<lv2/core/lv2.h>)
#include <lv2/core/lv2.h>
#include <lv2/urid/urid.h>
#include <lv2/worker/worker.h>
#include <lv2/state/state.h>
#else
#ifdef RESOMATCHA_REQUIRE_LV2_SDK
#error "Official LV2 SDK headers are required (install lv2-dev)"
#endif
// Minimal ABI subset of LV2 1.x, for builds without SDK. Prefer SDK headers.
#include <cstdint>
#include <cstddef>
extern "C" {
typedef void* LV2_Handle;
struct LV2_Feature {const char* URI; void* data;};
struct LV2_Descriptor {const char* URI; LV2_Handle (*instantiate)(const LV2_Descriptor*,double,const char*,const LV2_Feature*const*);void (*connect_port)(LV2_Handle,uint32_t,void*);void(*activate)(LV2_Handle);void(*run)(LV2_Handle,uint32_t);void(*deactivate)(LV2_Handle);void(*cleanup)(LV2_Handle);const void*(*extension_data)(const char*);};
using LV2_URID=uint32_t;struct LV2_URID_Map{void* handle;LV2_URID(*map)(void*,const char*);};
using LV2_Worker_Respond_Handle=void*;enum LV2_Worker_Status{LV2_WORKER_SUCCESS=0,LV2_WORKER_ERR_UNKNOWN=1,LV2_WORKER_ERR_NO_SPACE=2};using LV2_Worker_Respond_Function=LV2_Worker_Status(*)(LV2_Worker_Respond_Handle,uint32_t,const void*);
struct LV2_Worker_Schedule{void* handle;LV2_Worker_Status(*schedule_work)(void*,uint32_t,const void*);};struct LV2_Worker_Interface{LV2_Worker_Status(*work)(LV2_Handle,LV2_Worker_Respond_Function,LV2_Worker_Respond_Handle,uint32_t,const void*);LV2_Worker_Status(*work_response)(LV2_Handle,uint32_t,const void*);LV2_Worker_Status(*end_run)(LV2_Handle);};
enum LV2_State_Status{LV2_STATE_SUCCESS=0,LV2_STATE_ERR_UNKNOWN=1,LV2_STATE_ERR_BAD_TYPE=2,LV2_STATE_ERR_BAD_FLAGS=3,LV2_STATE_ERR_NO_FEATURE=4,LV2_STATE_ERR_NO_PROPERTY=5,LV2_STATE_ERR_NO_SPACE=6};using LV2_State_Handle=void*;using LV2_State_Store_Function=LV2_State_Status(*)(LV2_State_Handle,uint32_t,const void*,size_t,uint32_t,uint32_t);using LV2_State_Retrieve_Function=const void*(*)(LV2_State_Handle,uint32_t,size_t*,uint32_t*,uint32_t*);struct LV2_State_Interface{LV2_State_Status(*save)(LV2_Handle,LV2_State_Store_Function,LV2_State_Handle,uint32_t,const LV2_Feature*const*);LV2_State_Status(*restore)(LV2_Handle,LV2_State_Retrieve_Function,LV2_State_Handle,uint32_t,const LV2_Feature*const*);};struct LV2_State_Map_Path{void* handle;char*(*abstract_path)(void*,const char*);char*(*absolute_path)(void*,const char*);};struct LV2_State_Free_Path{void* handle;void(*free_path)(void*,char*);};
}
#endif
