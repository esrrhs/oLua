local function f()
    local fns={}
    local sum=0
    for i=1,3 do
        local record={x=2,y=3}
        fns[i]=function() return record.x end
        sum=sum+record.x+record.y
    end
    return sum,fns[1]()
end
return f()
