cmake_minimum_required(VERSION 3.21)
project(GTModManager VERSION 0.1.0 LANGUAGES CXX)

find_package(Qt6 6.4 REQUIRED COMPONENTS Widgets Network)

add_library(gtmodmanager_ui STATIC mainwindow.cpp mainwindow.h theme.h gameprofiles.cpp gameprofiles.h)
target_compile_features(gtmodmanager_ui PUBLIC cxx_std_17)
target_link_libraries(gtmodmanager_ui PUBLIC Qt6::Widgets Qt6::Network)
target_include_directories(gtmodmanager_ui PUBLIC .)

qt_add_executable(gtmodmanager WIN32 main.cpp)
target_link_libraries(gtmodmanager PRIVATE gtmodmanager_ui)

include(CTest)
if(BUILD_TESTING)
    qt_add_executable(desktop_smoke tests/smoke.cpp)
    target_link_libraries(desktop_smoke PRIVATE gtmodmanager_ui)
    add_test(NAME desktop_smoke COMMAND desktop_smoke)
    set_tests_properties(desktop_smoke PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
endif()
