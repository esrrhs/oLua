local hits=0
local function foo(t)
    hits=hits+1
    t.x=t.x
    return t.x
end
local function f()
    local sum=0
    for i=1,3 do
        local record={x=2,y=3}
        sum=sum+foo(record)+record.y
    end
    return sum,hits
end
return f()
