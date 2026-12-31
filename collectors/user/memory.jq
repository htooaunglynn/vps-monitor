def counter:
  if test("^[0-9]{1,16}\\z") then tonumber | if .<=9007199254740991 then . else null end else null end;
def limit($a;$b):
  [$a,$b] | map(if .=="max" then . else counter end) |
  if index(null)!=null then null else min end;
def event($name):
  [$events|split("\n")[]|select(startswith($name+" "))|split(" ")|
    if length==2 then .[1]|counter else null end] | if length==1 then .[0] else null end;
def delta($old):
  if type=="number" and ($old|type)=="number" and . >= $old then .-$old else null end;
def psi($kind):
  [$pressure|split("\n")[]|select(startswith($kind+" "))|
   capture("^[a-z]+ avg10=(?<avg10>[0-9]+[.][0-9]+) avg60=(?<avg60>[0-9]+[.][0-9]+) avg300=(?<avg300>[0-9]+[.][0-9]+) total=(?<total_us>[0-9]+)\\z") |
   .total_us |= counter | (.avg10,.avg60,.avg300) |= tonumber |
   select(.total_us!=null and ([.avg10,.avg60,.avg300]|max)<=100)] |
   if length==1 then .[0] else null end;
{
  current_bytes:($current|counter), high_bytes:limit($high;$parentHigh), max_bytes:limit($max;$parentMax),
  swap_current_bytes:($swap|counter), swap_max_bytes:limit($swapMax;$parentSwap),
  pressure:{some:psi("some"), full:psi("full")},
  oom:event("oom"), oom_kill:event("oom_kill")
} | .oom_delta=(.oom|delta($previous.oom)) | .oom_kill_delta=(.oom_kill|delta($previous.oom_kill))
